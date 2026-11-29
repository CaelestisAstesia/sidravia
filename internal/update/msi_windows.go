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
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/msi"
)

const msiWorkerVerb = "msi-run-internal"

type msiOperation struct {
	Token, Archive, Installation string
	Updater, Caller              uint32
	Candidate                    release.Candidate
	Manifest, Signature          []byte
	RestartMode, LogLevel        string
	Before                       daemonctl.Identity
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
		op.RestartMode, op.LogLevel = before.Status.Mode, before.Status.LogLevel
		if op.RestartMode != "desktop" && op.RestartMode != "headless" {
			return nil, errOperation
		}
	}
	if parent, err := winproc.ObserveParent(); err == nil {
		defer parent.Close()
		if ownsInstalledProcess(parent, self, installation, "sidraviactl.exe") {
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
	log, err := os.OpenFile(filepath.Join(childDir, "worker.log"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	child, err := winproc.StartApplicationWithLog(worker, []string{msiWorkerVerb, spec}, os.Environ(), log)
	if err != nil {
		return nil, err
	}
	defer func() {
		if handedOver {
			_ = child.Process.Release()
		} else {
			err = errors.Join(err, cancelUpdateWorker(child), preserveMSIWorkerFailure(cache, log))
		}
	}()
	wait, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := winproc.WaitForEventOrExit(wait, ready, child.Process); err != nil {
		return nil, err
	}
	if err := quiesceInstallation(wait, installation, id, self, op.Token, before); err != nil {
		return nil, err
	}
	if err := windows.SetEvent(proceed); err != nil {
		return nil, err
	}
	handedOver = true
	return &applyResult{HandedOver: true, ApplicationRecovery: "pending", Authentication: "not_evaluated"}, nil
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
	return store.Replace(context.Background(), filepath.Join(cache, "msi-worker-last-failure.json"), record)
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
	facts, err := layout.Inspect(op.Installation)
	if err != nil || facts.Package != "msi" || !filepath.IsAbs(op.Archive) || filepath.Base(op.Archive) != op.Candidate.Name {
		return release.ErrMetadata
	}
	proof, err := release.PublisherTrust().Verify(op.Manifest, op.Signature, op.Candidate.Version)
	if err != nil {
		return err
	}
	asset, err := proof.Asset(op.Candidate)
	if err != nil || asset.Kind != release.MSIInstaller || asset.OS != "windows" || asset.Arch != runtime.GOARCH {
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
	installationOp, installErr := executeMSI(spec, ready, proceed, parent, caller, op, proof, pin)
	releaseGate()
	if installationOp == nil {
		return installErr
	}
	return errors.Join(installErr, installationOp.Restore())
}

func executeMSI(spec string, ready, proceed windows.Handle, updater, caller *winproc.Process, op msiOperation, proof release.VerifiedRelease, pin *os.File) (*msi.Upgrade, error) {
	installationOp, err := msi.PrepareUpgrade(msi.UpgradePlan{
		Token: op.Token, Archive: op.Archive, Installation: op.Installation, Candidate: op.Candidate,
		Manifest: op.Manifest, Signature: op.Signature, RestartMode: op.RestartMode, LogLevel: op.LogLevel,
		Before: op.Before,
	}, proof, pin)
	if err != nil {
		return nil, fmt.Errorf("prepare MSI upgrade: %w", err)
	}
	if err := windows.SetEvent(ready); err != nil {
		return nil, errors.Join(err, installationOp.Cancel())
	}
	wait, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	if err := waitUpdateEvent(wait, proceed); err != nil {
		return nil, errors.Join(err, installationOp.Cancel())
	}
	if err := updater.Wait(wait); err != nil {
		return nil, err
	}
	if caller != nil {
		if err := caller.Wait(wait); err != nil {
			return nil, err
		}
	}
	directory := filepath.Dir(spec)
	return installationOp, installationOp.Apply(filepath.Join(directory, "installation.log"), filepath.Join(directory, "cleanup.log"))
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
