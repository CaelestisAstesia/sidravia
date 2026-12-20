//go:build windows

package msi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/installation/layout"
	msiinstall "sidravia/internal/installation/msi"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
)

const (
	msiAwaitingResult = "pending"
	msiNotCommitted   = "not_committed"
	msiCleanupPending = "cleanup_pending"
	msiCompleted      = "completed"
	msiUnconfirmed    = "unconfirmed"
)

var errMSIInstallationReplaced = errors.New("MSI update receipt belongs to a different installation generation")

type sessionRecoveryOutcome struct {
	ConfigurationID string `json:"configurationId"`
	SessionID       string `json:"sessionId,omitempty"`
	Dispatch        string `json:"dispatch"`
	Authentication  string `json:"authentication,omitempty"`
	ErrorCode       string `json:"errorCode,omitempty"`
}

type msiOutcome struct {
	TargetVersion        string                   `json:"targetVersion"`
	State                string                   `json:"state"`
	ExitCode             int                      `json:"exitCode"`
	CleanupExitCode      *int                     `json:"cleanupExitCode,omitempty"`
	Recovery             string                   `json:"applicationRecovery,omitempty"`
	InstallationReplaced bool                     `json:"installationReplaced,omitempty"`
	StartedAt            time.Time                `json:"startedAt"`
	FinishedAt           time.Time                `json:"finishedAt"`
	CleanupFinishedAt    time.Time                `json:"cleanupFinishedAt,omitempty"`
	RestartRequestedAt   time.Time                `json:"restartRequestedAt"`
	RestartPID           int                      `json:"restartPid,omitempty"`
	Sessions             []sessionRecoveryOutcome `json:"sessionRecovery,omitempty"`
	InterruptedOneShot   int                      `json:"interruptedOneShot,omitempty"`
}

func (tx msiTransaction) state(directory string, proof release.VerifiedRelease) (string, error) {
	old, target, err := tx.registrations(directory)
	if err != nil || (!old && !target) {
		return msiUnconfirmed, errors.Join(release.ErrMetadata, err)
	}
	if old {
		if err := verifyMSIGeneration(tx.Old, tx.OldGeneration); err != nil {
			return msiUnconfirmed, err
		}
	}
	if !target {
		desktop, err := msiinstall.HasDesktop(tx.Old)
		if err != nil || desktop != tx.Desktop {
			return msiUnconfirmed, errors.Join(release.ErrMetadata, err)
		}
		if err := verifyMSILaunchFiles(directory, desktop, tx.Baseline); err != nil {
			return msiUnconfirmed, err
		}
		return msiNotCommitted, nil
	}
	if err := verifyMSIGeneration(tx.Target, tx.Token); err != nil {
		return msiUnconfirmed, err
	}
	desktop, err := msiinstall.HasDesktop(tx.Target)
	if err != nil || desktop != tx.Desktop {
		return msiUnconfirmed, errors.Join(release.ErrMetadata, err)
	}
	if err := tx.targetFiles(directory, desktop, proof); err != nil {
		return msiUnconfirmed, err
	}
	if old {
		return msiCleanupPending, nil
	}
	return msiCompleted, nil
}

func verifyMSIGeneration(product msiinstall.Product, expected string) error {
	current, err := msiinstall.Generation(product.Code)
	if err != nil {
		return err
	}
	if current != expected {
		return errMSIInstallationReplaced
	}
	return nil
}

func runInstaller(operation, target, log string, properties ...string) (int, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return -1, err
	}
	args := []string{operation, target, "/qn", "/norestart"}
	if log != "" {
		args = append(args, "/L*V", log)
	}
	cmd := exec.Command(filepath.Join(system, "msiexec.exe"), append(args, properties...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) {
			return status.ExitCode(), fmt.Errorf("Windows Installer returned %d", status.ExitCode())
		}
		return -1, err
	}
	return 0, nil
}

// removeOldMSI only accepts the predecessor of this signed, now installed
// target. A missing predecessor turns a repeated recovery into a no-op.
func (tx *msiTransaction) removeOldMSI(directory string, proof release.VerifiedRelease, log string) error {
	state, err := tx.state(directory, proof)
	tx.Outcome.State = state
	if err != nil || state != msiCleanupPending {
		return err
	}
	// This direct removal is an upgrade continuation, so keep the user's
	// integration for the verified replacement at the same directory.
	code, removeErr := runInstaller("/x", tx.Old.Code, log, "SIDRAVIAPRESERVEUSERINTEGRATION=1")
	tx.Outcome.CleanupExitCode = &code
	tx.Outcome.CleanupFinishedAt = time.Now().UTC()
	tx.Outcome.State, err = tx.state(directory, proof)
	if tx.Outcome.State == msiCompleted {
		return nil
	}
	return errors.Join(errors.New("MSI predecessor removal incomplete"), removeErr, err)
}

func reconcileMSI(ctx context.Context, directory string) (msiTransaction, error) {
	releaseGate, err := winmutex.AcquireInstallation()
	if err != nil {
		return msiTransaction{}, err
	}
	defer releaseGate()
	tx, exists, err := loadMSITransaction(ctx)
	if err != nil || !exists {
		return msiTransaction{}, err
	}
	proof, err := tx.verify()
	if err != nil {
		return msiTransaction{}, err
	}
	if tx.Outcome.InstallationReplaced {
		return tx, nil
	}
	state, err := tx.state(directory, proof)
	if errors.Is(err, errMSIInstallationReplaced) && tx.retireReinstalledReceipt(directory, proof) {
		return tx, tx.saveResult()
	}
	if tx.Outcome.needsReboot() {
		return tx, errors.New("restart required before MSI recovery")
	}
	if err == nil && state == msiCleanupPending {
		logRoot, logErr := layout.UpdateCacheRoot()
		if logErr != nil {
			return tx, logErr
		}
		archive, pathErr := tx.proofArchive(logRoot)
		if pathErr != nil {
			return tx, pathErr
		}
		pin, pinErr := winproc.PinExecutable(archive, tx.Candidate.Size, tx.Candidate.SHA256)
		if pinErr != nil {
			return tx, pinErr
		}
		signedTarget, packageErr := msiinstall.ReadPackage(archive)
		if packageErr != nil || signedTarget != tx.Target {
			return tx, errors.Join(release.ErrUntrusted, packageErr, pin.Close())
		}
		evidence, logErr := os.MkdirTemp(logRoot, "msi-recovery-")
		if logErr != nil {
			return tx, errors.Join(logErr, pin.Close())
		}
		err = errors.Join(tx.removeOldMSI(directory, proof, filepath.Join(evidence, "cleanup.log")), pin.Close())
	} else {
		tx.Outcome.State = state
	}
	return tx, errors.Join(err, tx.saveResult())
}

func (out msiOutcome) needsReboot() bool {
	boot := time.Now().Add(-windows.DurationSinceBoot())
	isPending := func(code int, finished time.Time) bool {
		return (code == 3010 || code == 1641) && (finished.IsZero() || !boot.After(finished))
	}
	return isPending(out.ExitCode, out.FinishedAt) ||
		(out.CleanupExitCode != nil && isPending(*out.CleanupExitCode, out.CleanupFinishedAt))
}

func clearPriorMSIProof(directory string) error {
	tx, exists, err := loadMSITransaction(context.Background())
	if !exists || err != nil {
		return err
	}
	proof, err := tx.verify()
	if err != nil {
		return err
	}
	if tx.Outcome.InstallationReplaced {
		return tx.retirePrior(directory)
	}
	state, err := tx.state(directory, proof)
	if errors.Is(err, errMSIInstallationReplaced) && tx.retireReinstalledReceipt(directory, proof) {
		return tx.retirePrior(directory)
	}
	if tx.Outcome.needsReboot() {
		return errors.New("restart required before updating Sidravia")
	}
	if err == nil && (state == msiCompleted || state == msiNotCommitted) {
		tx.Outcome.State = state
		return tx.retirePrior(directory)
	}
	// A new installation after normal uninstall can have a different
	// ProductCode at the same root. A terminal receipt may retire only its
	// proof file once both of its original registrations are absent.
	if tx.Outcome.State == msiCompleted || tx.Outcome.State == msiNotCommitted {
		_, old, oldErr := msiinstall.Registration(tx.Old.Code, directory)
		_, target, targetErr := msiinstall.Registration(tx.Target.Code, directory)
		if oldErr == nil && targetErr == nil && !old && !target {
			return tx.retirePrior(directory)
		}
	}
	return errors.Join(errors.New("previous MSI transaction needs recovery"), err)
}

// Only the next worker holds the update mutex after the previous worker
// finished restoring the application. Keep the latest logs until then.
func (tx msiTransaction) retirePrior(directory string) error {
	if err := tx.saveResult(); err != nil {
		return err
	}
	if tx.Outcome.needsReboot() || (tx.Outcome.State != msiCompleted && tx.Outcome.State != msiNotCommitted) ||
		(tx.Outcome.Recovery != "confirmed" && tx.Outcome.Recovery != "not_requested") {
		return nil
	}
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	prior := WorkerRequest{Installation: directory, Token: tx.Token, Candidate: tx.Candidate, Manifest: tx.Manifest, Signature: tx.Signature}
	return prior.retireWorkspaces(base)
}

// A sole matching registration with a different generation can replace this
// receipt only after its files are still verified. In particular, both active
// ProductCodes require recovery evidence and cannot be discarded this way.
func (tx *msiTransaction) retireReinstalledReceipt(directory string, proof release.VerifiedRelease) bool {
	old, target, err := tx.registrations(directory)
	if err != nil || old == target {
		return false
	}
	if target {
		desktop, err := msiinstall.HasDesktop(tx.Target)
		if err != nil || tx.targetFiles(directory, desktop, proof) != nil {
			return false
		}
	} else if verifyMSILaunchFiles(directory, false, tx.Baseline) != nil {
		// Changing from Core to Desktop does not authenticate a new GUI from
		// an old Core-only receipt. Verify Core and suppress all old launches.
		return false
	}
	tx.Outcome.State = msiNotCommitted
	if target {
		tx.Outcome.State = msiCompleted
	}
	tx.Outcome.InstallationReplaced = true
	tx.RestartMode = ""
	tx.RecoveryIntent = nil
	tx.Outcome.Sessions = nil
	tx.Outcome.InterruptedOneShot = 0
	tx.Outcome.Recovery = "not_requested"
	tx.Outcome.RestartPID = 0
	tx.Outcome.RestartRequestedAt = time.Time{}
	return true
}
