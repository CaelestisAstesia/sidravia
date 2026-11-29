//go:build windows

package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/document/securefile"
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
	RestartDesktop               bool
}

type msiOutcome struct {
	TargetVersion      string    `json:"targetVersion"`
	State              string    `json:"state"`
	ExitCode           int       `json:"exitCode"`
	StartedAt          time.Time `json:"startedAt"`
	FinishedAt         time.Time `json:"finishedAt"`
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
		Updater: self.PID, Candidate: candidate, Manifest: manifest, Signature: signature,
		RestartDesktop: before.Status != nil && before.Status.Mode == "desktop",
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
	if err := quiesceQt(wait, installation, id, self, op.Token); err != nil {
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

	releaseGate, err := winmutex.AcquireInstallation()
	if err != nil {
		return err
	}
	result, installErr := executeMSI(spec, ready, proceed, parent, caller, op)
	releaseGate()
	if result.State == "" {
		return installErr
	}
	// Whether installation succeeds or rolls back, let the installed desktop
	// resume and make the persisted result available to the test and UI.
	if op.RestartDesktop && result.ExitCode != 3010 && result.ExitCode != 1641 {
		child := exec.Command(filepath.Join(op.Installation, "Sidravia.exe"), "--start-visible")
		child.Dir = op.Installation
		if err := child.Start(); err == nil {
			result.RestartRequestedAt = time.Now().UTC()
			_ = child.Process.Release()
		} else {
			installErr = errors.Join(installErr, err)
		}
	}
	data, err = json.Marshal(result)
	if err != nil {
		return errors.Join(installErr, err)
	}
	outcome, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return errors.Join(installErr, err)
	}
	return errors.Join(installErr, outcome.Replace(context.Background(), filepath.Join(filepath.Dir(filepath.Dir(spec)), msiOutcomeName), data))
}

func executeMSI(spec string, ready, proceed windows.Handle, updater, caller *winproc.Process, op msiOperation) (msiOutcome, error) {
	if err := windows.SetEvent(ready); err != nil {
		return msiOutcome{}, err
	}
	wait, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	if err := waitQtReady(wait, proceed); err != nil {
		return msiOutcome{}, err
	}
	if err := updater.Wait(wait); err != nil {
		return msiOutcome{}, err
	}
	if caller != nil {
		if err := caller.Wait(wait); err != nil {
			return msiOutcome{}, err
		}
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return msiOutcome{}, err
	}
	result := msiOutcome{TargetVersion: op.Candidate.Version, State: "failed", ExitCode: -1, StartedAt: time.Now().UTC()}
	cmd := exec.Command(filepath.Join(system, "msiexec.exe"), "/i", op.Archive, "/qn", "/norestart",
		"/L*V", filepath.Join(filepath.Dir(spec), "installation.log"))
	err = cmd.Run()
	result.FinishedAt = time.Now().UTC()
	if err == nil {
		result.State, result.ExitCode = "completed", 0
		return result, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		if result.ExitCode == 3010 || result.ExitCode == 1641 {
			result.State = "restart_required"
		}
		err = fmt.Errorf("Windows Installer returned %s", strconv.Itoa(result.ExitCode))
	}
	return result, err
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

func readMSIStatus(ctx context.Context, cache, version string) (any, string, error) {
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return nil, "", err
	}
	data, exists, err := store.Read(ctx, filepath.Join(cache, msiOutcomeName), 2048)
	if err != nil || !exists {
		return nil, "", err
	}
	var result msiOutcome
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, "", err
	}
	const retry = "Windows Installer 更新未完成，可重新检查并重试。"
	switch result.State {
	case "completed":
		current, currentErr := release.ParseVersion(version)
		target, targetErr := release.ParseVersion(result.TargetVersion)
		if currentErr == nil && targetErr == nil && current.Compare(target) >= 0 {
			return result, "Windows Installer 更新完成，当前版本已确认。", nil
		}
		result.State = "version_unconfirmed"
		return result, "Windows Installer 已完成，但当前程序版本未确认。请检查版本。", nil
	case "restart_required":
		return result, "安装已完成，需要重启 Windows。", nil
	default:
		return result, retry, nil
	}
}
