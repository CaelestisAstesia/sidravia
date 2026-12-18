//go:build windows

package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/background/logging"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/msi"
	"sidravia/internal/update/invocation"
)

type msiOperation struct {
	Token, Archive, Installation string
	Updater, Caller              uint32
	Daemon, Desktop              uint32
	Candidate                    release.Candidate
	Manifest, Signature          []byte
	RestartMode, LogLevel        string
	Before                       daemonctl.Identity
}

func applyMSI(ctx context.Context, installation layout.Layout, id daemonctl.Identity, candidate release.Candidate, proof release.VerifiedRelease, archive string) (_ *applyResult, err error) {
	logger := logging.Process(ctx)
	phase := "verify_package"
	defer func() {
		if err != nil {
			logger.Debug("MSI 协调进程无法完成交接", "event", "msi_handoff_failure", "phase", phase, "reason_code", msiPhaseReason(err))
		}
	}()
	pin, err := winproc.PinExecutable(archive, candidate.Size, candidate.SHA256)
	if err != nil {
		return nil, errors.Join(errSourceProof, err)
	}
	defer pin.Close()
	phase = "verify_coordinator"
	self, err := winproc.Observe(uint32(os.Getpid()))
	if err != nil {
		return nil, err
	}
	defer self.Close()
	if !ownsInstalledProcess(self, self, installation, "sidraviaupdater.exe") {
		return nil, winproc.ErrPeer
	}

	ns, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return nil, err
	}
	before, err := daemonctl.ProbeApplication(ctx, id, ns)
	if err != nil {
		return nil, err
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	manifest, signature := proof.Proof()
	op := msiOperation{
		Token: hex.EncodeToString(token[:]), Archive: archive, Installation: installation.ExecutableDirectory,
		Updater: self.PID, Candidate: candidate, Manifest: manifest, Signature: signature, Before: id,
	}
	if before.State == daemonctl.ProbeReachable && before.Status != nil {
		op.Daemon = uint32(before.Info.PID)
		if before.Status.DesktopOwnerPID != nil {
			op.Desktop = uint32(*before.Status.DesktopOwnerPID)
		}
		op.RestartMode, op.LogLevel = before.Status.Mode, before.Status.LogLevel
		if op.RestartMode != "desktop" && op.RestartMode != "headless" {
			return nil, errOperation
		}
	}
	guiCaller := false
	if parent, err := winproc.ObserveParent(); err == nil {
		defer parent.Close()
		if ownsInstalledProcess(parent, self, installation, "sidraviactl.exe") {
			op.Caller = parent.PID
		}
		guiCaller = parent.Running() && ownsInstalledProcess(parent, self, installation, "Sidravia.exe")
	}

	phase = "prepare_worker"
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(base, "msi")
	operations := filepath.Join(cache, "operations")
	if err := securefile.EnsurePlainDirectory(operations); err != nil {
		return nil, err
	}
	childDir, err := os.MkdirTemp(operations, "operation-")
	if err != nil {
		return nil, err
	}
	handedOver, retainWorker := false, false
	defer func() {
		if !retainWorker {
			err = errors.Join(err, os.RemoveAll(childDir))
		}
	}()
	spec := filepath.Join(childDir, "operation.json")
	if err := writeMSIRecord(spec, op); err != nil {
		return nil, err
	}
	image, err := os.ReadFile(self.Path)
	if err != nil {
		return nil, err
	}
	worker := filepath.Join(childDir, "sidravia-msi-worker.exe")
	if err := os.WriteFile(worker, image, 0700); err != nil {
		return nil, err
	}

	ready, err := createUpdateEvent(msiEvent(op.Token, "ready"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(ready)
	proceed, err := createUpdateEvent(msiEvent(op.Token, "proceed"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(proceed)
	abort, err := createUpdateEvent(msiEvent(op.Token, "abort"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(abort)
	stopping, err := createUpdateEvent(msiEvent(op.Token, "stopping"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(stopping)
	log, err := os.OpenFile(filepath.Join(childDir, "worker.log"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	child, err := winproc.StartApplicationWithLog(worker, []string{invocation.WorkerVerb, spec}, os.Environ(), log)
	if err != nil {
		return nil, err
	}
	workerReady := false
	defer func() {
		if workerReady {
			if !handedOver {
				err = errors.Join(err, windows.SetEvent(abort))
			}
			err = errors.Join(err, child.Process.Release())
		} else {
			err = errors.Join(err, cancelUpdateWorker(child), preserveMSIWorkerFailure(cache, log))
		}
	}()
	wait, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	phase = "wait_for_worker"
	if err := winproc.WaitForEventOrExit(wait, ready, child.Process); err != nil {
		return nil, err
	}
	workerReady = true
	logging.Process(ctx).Debug("已确认 MSI 工作进程就绪", "event", "msi_handoff_phase", "phase", "worker_confirmed", "worker_pid", child.Process.Pid)
	// The ready worker owns completion or abort. Preserve its inputs and log
	// even if this coordinator returns without authorizing installation.
	retainWorker = true
	phase = "stop_application"
	var interruptedOneShot int
	if err := quiesceInstallation(wait, installation, id, self, op.Token, before, guiCaller, func(intent maintenance.Intent) error {
		if err := msi.BindRecoveryIntent(wait, op.Token, intent); err != nil {
			return err
		}
		interruptedOneShot = intent.InterruptedOneShot
		if interruptedOneShot > 0 {
			fmt.Fprintf(os.Stderr, "本次更新将断开 %d 条临时连接，更新完成后不会恢复。\n", interruptedOneShot)
			logging.Process(wait).Warn("临时连接将在更新时断开，更新后不会恢复", "event", "msi_one_shot_interrupted", "count", intent.InterruptedOneShot)
		}
		return windows.SetEvent(stopping)
	}); err != nil {
		return nil, err
	}
	phase = "authorize_installation"
	if err := windows.SetEvent(proceed); err != nil {
		return nil, err
	}
	handedOver = true
	return &applyResult{HandedOver: true, ApplicationRecovery: "pending", Authentication: "not_evaluated", InterruptedOneShot: interruptedOneShot}, nil
}

func preserveMSIWorkerFailure(cache string, log *os.File) error {
	const limit = 16 << 10
	data, err := io.ReadAll(io.NewSectionReader(log, 0, limit+1))
	if err != nil || len(data) == 0 {
		return err
	}
	record, err := json.Marshal(struct {
		WorkerLog string `json:"workerLog"`
		Truncated bool   `json:"truncated"`
	}{string(data[:min(len(data), limit)]), len(data) > limit})
	if err != nil {
		return err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	return store.Replace(context.Background(), filepath.Join(cache, "failure.json"), record)
}

func msiEvent(token, action string) string {
	return "Local\\Sidravia-MSI-" + token + "-" + action
}

// runMSIWorker runs from the isolated cache copy so Windows Installer can
// replace all installed executables. Reauthenticate the input before signaling
// readiness, with the MSI open without write/delete sharing through installation.
func runMSIWorker(ctx context.Context, args []string) (handled bool, err error) {
	if !invocation.Worker(args) {
		return false, nil
	}
	logger := logging.Process(ctx)
	logger.Info("开始 MSI 安装交接", "event", "msi_worker_started")
	if len(args) != 2 || !filepath.IsAbs(args[1]) {
		logger.Warn("MSI 工作进程参数无效", "event", "msi_worker_failed", "phase", "parse_worker_args", "reason_code", "invalid_metadata")
		return true, release.ErrMetadata
	}
	err = installMSI(ctx, args[1])
	if err == nil {
		logger.Info("MSI 工作进程已结束", "event", "msi_worker_finished")
	}
	return true, err
}

func msiPhaseReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, release.ErrMetadata):
		return "invalid_metadata"
	case errors.Is(err, release.ErrUntrusted):
		return "publisher_untrusted"
	case errors.Is(err, winproc.ErrPeer):
		return "peer_rejected"
	default:
		return "operation_failed"
	}
}

func installMSI(ctx context.Context, spec string) (err error) {
	logger := logging.Process(ctx)
	phase := "read_worker_request"
	defer func() {
		if err != nil {
			logger.Warn("MSI 工作进程未正常完成", "event", "msi_worker_failed", "phase", phase, "reason_code", msiPhaseReason(err))
		}
	}()
	data, err := os.ReadFile(spec)
	if err != nil {
		return err
	}
	var op msiOperation
	if len(data) > 2*release.ReleaseManifestLimit || json.Unmarshal(data, &op) != nil {
		return release.ErrMetadata
	}
	token, err := hex.DecodeString(op.Token)
	if err != nil || len(token) != 16 {
		return release.ErrMetadata
	}
	installation := layout.Layout{Mode: layout.ModeInstalled, ExecutableDirectory: op.Installation}
	facts, err := layout.Inspect(op.Installation)
	if err != nil || !facts.IsPerUserMSI() || !filepath.IsAbs(op.Archive) || filepath.Base(op.Archive) != op.Candidate.Name {
		return release.ErrMetadata
	}
	phase = "verify_publisher"
	proof, err := release.PublisherTrust().Verify(op.Manifest, op.Signature, op.Candidate.Version)
	if err != nil {
		return err
	}
	asset, err := proof.Asset(op.Candidate)
	if err != nil || asset.Kind != release.MSIInstaller || asset.OS != "windows" || asset.Arch != runtime.GOARCH {
		return release.ErrUntrusted
	}
	phase = "pin_package"
	pin, err := winproc.PinExecutable(op.Archive, op.Candidate.Size, op.Candidate.SHA256)
	if err != nil {
		return err
	}
	defer pin.Close()

	phase = "verify_processes"
	self, err := winproc.Observe(uint32(os.Getpid()))
	if err != nil {
		return err
	}
	defer self.Close()
	parent, err := winproc.ObserveParent()
	if err != nil {
		return err
	}
	defer parent.Close()
	if parent.PID != op.Updater || !ownsInstalledProcess(parent, self, installation, "sidraviaupdater.exe") {
		return winproc.ErrPeer
	}
	var caller *winproc.Process
	if op.Caller != 0 {
		caller, err = winproc.Observe(op.Caller)
		if err != nil {
			return err
		}
		defer caller.Close()
		if !ownsInstalledProcess(caller, self, installation, "sidraviactl.exe") {
			return winproc.ErrPeer
		}
	}

	logger = logger.With("updater_pid", parent.PID)
	logger.Debug("MSI 工作进程已验证交接方", "event", "msi_handoff_phase", "phase", "verified_parent")
	oldProcesses, err := msiShutdownPeers(op, self, installation)
	if err != nil {
		return err
	}
	for _, process := range oldProcesses {
		defer process.Close()
	}

	phase = "connect_handoff"
	ready, err := connectMSIEvent(msiEvent(op.Token, "ready"))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ready)
	proceed, err := connectMSIEvent(msiEvent(op.Token, "proceed"))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proceed)

	abort, err := connectMSIEvent(msiEvent(op.Token, "abort"))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(abort)
	stopping, err := connectMSIEvent(msiEvent(op.Token, "stopping"))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(stopping)

	phase = "acquire_update_lock"
	unlockOperation, err := winmutex.AcquireMSIUpdate()
	if err != nil {
		return err
	}
	defer unlockOperation()
	phase = "acquire_installation_gate"
	releaseGate, err := winmutex.AcquireInstallation()
	if err != nil {
		return err
	}
	phase = "execute_installation"
	installationOp, installErr := executeMSI(logger, spec, ready, proceed, abort, stopping, parent, caller, oldProcesses, op, proof, pin)
	if installationOp == nil {
		releaseGate()
		return installErr
	}
	armErr := installationOp.ArmSessionRecovery()
	releaseGate()
	if armErr != nil {
		return errors.Join(installErr, armErr)
	}
	return errors.Join(installErr, installationOp.Restore(logger))
}

func executeMSI(logger *slog.Logger, spec string, ready, proceed, abort, stopping windows.Handle, updater, caller *winproc.Process,
	oldProcesses []*winproc.Process, op msiOperation, proof release.VerifiedRelease, pin *os.File) (*msi.Upgrade, error) {
	installationOp, err := msi.PrepareUpgrade(msi.UpgradePlan{
		Token: op.Token, Archive: op.Archive, Installation: op.Installation, Candidate: op.Candidate,
		Manifest: op.Manifest, Signature: op.Signature, RestartMode: op.RestartMode, LogLevel: op.LogLevel,
		Before: op.Before,
	}, proof, pin)
	if err != nil {
		return nil, fmt.Errorf("prepare MSI upgrade: %w", err)
	}
	logger.Debug("MSI 工作进程已准备", "event", "msi_handoff_phase", "phase", "worker_ready")
	if err := windows.SetEvent(ready); err != nil {
		return nil, errors.Join(err, installationOp.Cancel(false))
	}
	wait, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	logger.Log(wait, logging.LevelTrace, "等待安装交接决定", "event", "msi_handoff_wait", "phase", "wait_for_decision")
	allowed, decisionErr := waitUpdateDecision(wait, proceed, abort)
	if err := installationOp.ReadRecoveryIntent(allowed); err != nil {
		logger.Warn("MSI 恢复意图未能确认", "event", "msi_recovery_intent_unconfirmed")
		signal, signalErr := windows.WaitForSingleObject(stopping, 0)
		return nil, errors.Join(err, signalErr,
			installationOp.Cancel(signalErr != nil || signal == windows.WAIT_OBJECT_0))
	}
	if !allowed || decisionErr != nil {
		code := "coordinator_aborted"
		if decisionErr != nil {
			code = "decision_unconfirmed"
		}
		logger.Warn("MSI 安装未获得交接确认", "event", "msi_handoff_not_authorized", "reason_code", code)
	}
	if !allowed || decisionErr != nil {
		signal, signalErr := windows.WaitForSingleObject(stopping, 0)
		if signalErr != nil || signal != windows.WAIT_OBJECT_0 {
			return nil, errors.Join(decisionErr, signalErr, installationOp.Cancel(signalErr != nil))
		}
		// A failed acknowledgement can hide an accepted shutdown. Wait on
		// the original, authenticated processes before automatically restoring.
		exits, stopWaiting := context.WithTimeout(context.Background(), 8*time.Second)
		defer stopWaiting()
		for _, process := range oldProcesses {
			if err := process.Wait(exits); err != nil {
				return nil, errors.Join(decisionErr, err, installationOp.Cancel(true))
			}
		}
		return installationOp, errors.Join(decisionErr, installationOp.Cancel(true))
	}
	if err := updater.Wait(wait); err != nil {
		return installationOp, errors.Join(err, installationOp.Cancel(true))
	}
	if caller != nil {
		if err := caller.Wait(wait); err != nil {
			return installationOp, errors.Join(err, installationOp.Cancel(true))
		}
	}
	directory := filepath.Dir(spec)
	return installationOp, installationOp.Apply(logger, filepath.Join(directory, "installation.log"), filepath.Join(directory, "cleanup.log"))
}

func msiShutdownPeers(op msiOperation, self *winproc.Process, installation layout.Layout) ([]*winproc.Process, error) {
	if op.RestartMode == "" && (op.Daemon != 0 || op.Desktop != 0) ||
		op.RestartMode != "" && op.Daemon == 0 ||
		(op.RestartMode == "desktop") != (op.Desktop != 0) {
		return nil, winproc.ErrPeer
	}
	var observed []*winproc.Process
	for _, peer := range []struct {
		pid  uint32
		name string
	}{{op.Daemon, "sidraviad.exe"}, {op.Desktop, "Sidravia.exe"}} {
		if peer.pid == 0 {
			continue
		}
		process, err := winproc.Observe(peer.pid)
		if err == nil && ownsInstalledProcess(process, self, installation, peer.name) {
			observed = append(observed, process)
			continue
		}
		if process != nil {
			process.Close()
		}
		for _, found := range observed {
			found.Close()
		}
		return nil, errors.Join(winproc.ErrPeer, err)
	}
	return observed, nil
}

func connectMSIEvent(name string) (windows.Handle, error) {
	value, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return windows.OpenEvent(windows.SYNCHRONIZE|windows.EVENT_MODIFY_STATE, false, value)
}

func writeMSIRecord(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
