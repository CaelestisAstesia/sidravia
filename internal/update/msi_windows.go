//go:build windows

package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/request"
)

const msiWorkerVerb = "msi-run-internal"
const msiOutcomeName = "msi-outcome.json"

type msiOperation struct {
	Token, Archive, Installation string
	Updater, Caller              uint32
	Candidate                    release.Candidate
	Manifest, Signature          []byte
	RestartMode, LogLevel        string
	Before                       daemonctl.Identity
}

type msiOutcome struct {
	TargetVersion      string    `json:"targetVersion"`
	State              string    `json:"state"`
	ExitCode           int       `json:"exitCode"`
	CleanupExitCode    *int      `json:"cleanupExitCode,omitempty"`
	Recovery           string    `json:"applicationRecovery,omitempty"`
	StartedAt          time.Time `json:"startedAt"`
	FinishedAt         time.Time `json:"finishedAt"`
	CleanupFinishedAt  time.Time `json:"cleanupFinishedAt,omitempty"`
	RestartRequestedAt time.Time `json:"restartRequestedAt"`
}

func applyMSI(ctx context.Context, cache string, installation layout.Layout, id daemonctl.Identity, candidate release.Candidate, proof release.VerifiedRelease, archive string) (_ *applyResult, err error) {
	pin, err := winproc.PinExecutable(archive, candidate.Size, candidate.SHA256)
	if err != nil {
		return nil, errors.Join(errSourceProof, err)
	}
	defer pin.Close()
	self, err := winproc.Observe(uint32(os.Getpid()))
	if err != nil {
		return nil, err
	}
	defer self.Close()
	if !ownsQtProcess(self, self, installation, "sidraviaupdater.exe") {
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
		op.RestartMode, op.LogLevel = before.Status.Mode, before.Status.LogLevel
		if op.RestartMode != "desktop" && op.RestartMode != "headless" {
			return nil, errOperation
		}
	}
	if parent, err := winproc.ObserveParent(); err == nil {
		defer parent.Close()
		if ownsQtProcess(parent, self, installation, "sidraviactl.exe") {
			op.Caller = parent.PID
		}
	}

	childDir, err := os.MkdirTemp(cache, "msi-apply-")
	if err != nil {
		return nil, err
	}
	handedOver := false
	defer func() {
		if !handedOver {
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

	ready, err := openQtHandoffEvent(msiEvent(op.Token, "ready"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(ready)
	proceed, err := openQtHandoffEvent(msiEvent(op.Token, "proceed"))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(proceed)
	log, err := os.OpenFile(filepath.Join(childDir, "worker.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	child, err := winproc.StartApplicationWithLog(worker, []string{msiWorkerVerb, spec}, os.Environ(), log)
	_ = log.Close()
	if err != nil {
		return nil, err
	}
	defer func() {
		if handedOver {
			_ = child.Process.Release()
		} else {
			err = errors.Join(err, cancelQtMaintenance(child))
		}
	}()
	wait, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := waitQtReady(wait, ready); err != nil {
		return nil, err
	}
	if err := quiesceQt(wait, installation, id, self, op.Token, &before); err != nil {
		return nil, err
	}
	if err := windows.SetEvent(proceed); err != nil {
		return nil, err
	}
	handedOver = true
	return &applyResult{HandedOver: true, ApplicationRecovery: "pending", Authentication: "not_evaluated"}, nil
}

func msiEvent(token, action string) string {
	return "Local\\Sidravia-MSI-" + token + "-" + action
}

// runMSIWorker runs from the isolated cache copy so Windows Installer can
// replace all installed executables. Reauthenticate the input before signaling
// readiness, with the MSI open without write/delete sharing through installation.
func runMSIWorker(args []string) (handled bool, err error) {
	if len(args) == 0 || args[0] != msiWorkerVerb {
		return false, nil
	}
	if len(args) != 2 || !filepath.IsAbs(args[1]) {
		return true, release.ErrMetadata
	}
	return true, installMSI(args[1])
}

func installMSI(spec string) error {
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
	if !request.MSIInstallation(installation) || !filepath.IsAbs(op.Archive) || filepath.Base(op.Archive) != op.Candidate.Name {
		return release.ErrMetadata
	}
	proof, err := release.PublisherTrust().Verify(op.Manifest, op.Signature, op.Candidate.Version)
	if err != nil {
		return err
	}
	asset, err := proof.Asset(op.Candidate)
	if err != nil || asset.Kind != release.MSIGUIInstaller || asset.OS != "windows" || asset.Arch != runtime.GOARCH {
		return release.ErrUntrusted
	}
	pin, err := winproc.PinExecutable(op.Archive, op.Candidate.Size, op.Candidate.SHA256)
	if err != nil {
		return err
	}
	defer pin.Close()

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
	if parent.PID != op.Updater || !ownsQtProcess(parent, self, installation, "sidraviaupdater.exe") {
		return winproc.ErrPeer
	}
	var caller *winproc.Process
	if op.Caller != 0 {
		caller, err = winproc.Observe(op.Caller)
		if err != nil {
			return err
		}
		defer caller.Close()
		if !ownsQtProcess(caller, self, installation, "sidraviactl.exe") {
			return winproc.ErrPeer
		}
	}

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

	unlockOperation, err := winmutex.AcquireMSIUpdate()
	if err != nil {
		return err
	}
	defer unlockOperation()
	releaseGate, err := winmutex.AcquireInstallation()
	if err != nil {
		return err
	}
	tx, installErr := executeMSI(spec, ready, proceed, parent, caller, op, proof, pin)
	releaseGate()
	if tx.Outcome.State == "" {
		return installErr
	}
	if tx.Outcome.State != msiUnconfirmed && !tx.Outcome.needsReboot() {
		restartErr := tx.resume(op.Installation)
		if restartErr != nil {
			installErr = errors.Join(installErr, restartErr)
		}
	}
	return errors.Join(installErr, saveMSIRecovery(tx))
}

func saveMSIRecovery(tx msiTransaction) error {
	// A later updater can reconcile pending cleanup by installed-product state.
	// Serialize the second write with an explicit recovery request.
	unlock, err := winmutex.AcquireInstallation()
	if err != nil {
		return err
	}
	defer unlock()
	current, exists, err := loadMSITransaction(context.Background())
	if err != nil || !exists || current.Target != tx.Target || !current.Outcome.StartedAt.Equal(tx.Outcome.StartedAt) {
		return err
	}
	current.Outcome.Recovery = tx.Outcome.Recovery
	current.Outcome.RestartRequestedAt = tx.Outcome.RestartRequestedAt
	return current.save()
}

func restartMSI(op msiOperation, outcome *msiOutcome) error {
	var executable string
	var args []string
	switch op.RestartMode {
	case "":
		outcome.Recovery = "not_requested"
		return nil
	case "desktop":
		executable, args = "Sidravia.exe", []string{"--start-visible"}
	case "headless":
		executable, args = "sidraviactl.exe", []string{"daemon", "start"}
		if op.LogLevel != "" {
			args = append(args, "--log-level", op.LogLevel)
		}
	default:
		return release.ErrMetadata
	}
	child := exec.Command(filepath.Join(op.Installation, executable), args...)
	child.Dir = op.Installation
	if op.RestartMode == "headless" {
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
	if err := child.Start(); err != nil {
		outcome.Recovery = "failed"
		return err
	}
	outcome.RestartRequestedAt = time.Now().UTC()
	outcome.Recovery = "requested"
	if op.RestartMode == "desktop" {
		return child.Process.Release()
	}
	if err := child.Wait(); err != nil {
		outcome.Recovery = "failed"
		return err
	}
	outcome.Recovery = "confirmed"
	return nil
}

func executeMSI(spec string, ready, proceed windows.Handle, updater, caller *winproc.Process, op msiOperation, proof release.VerifiedRelease, pin *os.File) (msiTransaction, error) {
	if err := clearPriorMSIProof(op.Installation); err != nil {
		return msiTransaction{}, err
	}
	tx, err := prepareMSIUpgrade(op)
	if err != nil {
		return msiTransaction{}, err
	}
	if err := tx.preserveMSI(pin); err != nil {
		return msiTransaction{}, err
	}
	cancelHandoff := func(cause error) (msiTransaction, error) {
		tx.Outcome.State = msiNotCommitted
		tx.Outcome.Recovery = "not_requested"
		tx.Outcome.FinishedAt = time.Now().UTC()
		return msiTransaction{}, errors.Join(cause, tx.saveResult())
	}
	if err := windows.SetEvent(ready); err != nil {
		return cancelHandoff(err)
	}
	wait, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	if err := waitQtReady(wait, proceed); err != nil {
		return cancelHandoff(err)
	}
	if err := updater.Wait(wait); err != nil {
		return msiTransaction{}, err
	}
	if caller != nil {
		if err := caller.Wait(wait); err != nil {
			return msiTransaction{}, err
		}
	}
	code, installerErr := runInstaller("/i", op.Archive, filepath.Join(filepath.Dir(spec), "installation.log"))
	tx.Outcome.ExitCode = code
	tx.Outcome.State, err = tx.state(op.Installation, proof)
	if tx.Outcome.State == msiCleanupPending && code != 3010 && code != 1641 {
		err = tx.removeOldMSI(op.Installation, proof, filepath.Join(filepath.Dir(spec), "cleanup.log"))
	}
	tx.Outcome.FinishedAt = time.Now().UTC()
	if tx.Outcome.State == msiCompleted {
		installerErr = nil
	}
	return tx, errors.Join(installerErr, err, tx.saveResult())
}

func prepareMSIUpgrade(op msiOperation) (msiTransaction, error) {
	tx := msiTransaction{Token: op.Token, Candidate: op.Candidate, Manifest: op.Manifest, Signature: op.Signature,
		Outcome: msiOutcome{TargetVersion: op.Candidate.Version, State: msiAwaitingResult, ExitCode: -1, StartedAt: time.Now().UTC()}}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return tx, err
	}
	tx.OwnerSID = user.User.Sid.String()
	tx.Before = op.Before
	tx.RestartMode, tx.LogLevel, tx.Namespace = op.RestartMode, op.LogLevel, os.Getenv(launch.EnvNamespace)
	tx.Target, err = readMSIPackage(op.Archive)
	if err != nil {
		return tx, err
	}
	installed, err := msiInventory(op.Installation)
	if err != nil || len(installed) != 1 {
		return tx, errors.Join(release.ErrMetadata, err)
	}
	for _, product := range installed {
		tx.Old = product
	}
	proof, err := tx.verify()
	if err != nil {
		return tx, err
	}
	tx.Desktop, err = msiHasDesktop(tx.Old)
	if err != nil {
		return tx, err
	}
	tx.Baseline, err = snapshotMSILaunchFiles(op.Installation, tx.Desktop)
	if err != nil {
		return tx, err
	}
	if state, err := tx.state(op.Installation, proof); err != nil || state != msiNotCommitted {
		return tx, errors.Join(release.ErrMetadata, err)
	}

	return tx, nil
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

func readMSIStatus(ctx context.Context, directory, version string) (any, string, error) {
	tx, exists, err := loadMSITransaction(ctx)
	if err != nil || !exists {
		return nil, "", err
	}
	result := tx.Outcome
	if result.State == msiAwaitingResult {
		if unlock, gateErr := winmutex.AcquireInstallation(); gateErr == nil {
			proof, proofErr := tx.verify()
			if proofErr == nil {
				result.State, _ = tx.state(directory, proof)
			}
			unlock()
		}
	}
	if result.needsReboot() {
		return result, "Windows 安装需要重新启动电脑。", nil
	}
	switch result.State {
	case msiCompleted:
		if version != result.TargetVersion {
			result.State = "version_unconfirmed"
			return result, "安装已完成，请重新打开 Sidravia 确认版本。", nil
		}
		return result, "Windows Installer 更新完成。", nil
	case msiCleanupPending:
		return result, "新版已安装，旧版还需清理。可运行 sidraviactl update recover --confirm 重试。", nil
	case msiNotCommitted:
		return result, "新版未安装。可重新检查并重试更新。", nil
	case msiAwaitingResult:
		return result, "Windows Installer 正在更新。若更新已中断，可运行 sidraviactl update recover --confirm 检查安装结果。", nil
	default:
		return result, "无法确认 Windows Installer 结果。请检查当前安装与版本。", nil
	}
}
