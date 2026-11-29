//go:build windows

package msi

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	msiinstall "sidravia/internal/installation/msi"
	"sidravia/internal/release"
)

// UpgradePlan supplies the authenticated package and the application generation
// observed before the updater releases its running processes.
type UpgradePlan struct {
	Token, Archive, Installation string
	Candidate                    release.Candidate
	Manifest, Signature          []byte
	RestartMode, LogLevel        string
	Before                       daemonctl.Identity
}

// Upgrade owns the installed-product transaction across the process handoff.
type Upgrade struct {
	tx    msiTransaction
	plan  UpgradePlan
	proof release.VerifiedRelease
}

// PrepareUpgrade records the old and target identities before the process handoff.
// The caller holds both the per-user MSI operation lock and installation gate
// through Apply or Cancel. Restore runs with only the operation lock held.
func PrepareUpgrade(plan UpgradePlan, proof release.VerifiedRelease, pin *os.File) (*Upgrade, error) {
	if err := clearPriorMSIProof(plan.Installation); err != nil {
		return nil, err
	}
	tx, err := prepareMSIUpgrade(plan)
	if err != nil {
		return nil, err
	}
	if err := tx.preserveMSI(pin); err != nil {
		return nil, err
	}
	return &Upgrade{tx: tx, plan: plan, proof: proof}, nil
}

// Cancel records a handoff that ended before Windows Installer ran, with the
// MSI operation lock and installation gate still held.
func (op *Upgrade) Cancel(shutdownStarted bool) error {
	state, err := op.tx.state(op.plan.Installation, op.proof)
	op.tx.Outcome.State = state
	op.tx.Outcome.Recovery = "not_requested"
	if shutdownStarted && op.plan.RestartMode != "" {
		op.tx.Outcome.Recovery = "retry_required"
	}
	op.tx.Outcome.FinishedAt = time.Now().UTC()
	return errors.Join(err, op.tx.saveResult())
}

// Apply runs the installer after the application exits. The caller still holds
// the MSI operation lock and installation gate.
func (op *Upgrade) Apply(installationLog, cleanupLog string) error {
	code, installerErr := runInstaller("/i", op.plan.Archive, installationLog, "SIDRAVIAINSTALLGENERATION="+op.tx.Token)
	op.tx.Outcome.ExitCode = code
	state, err := op.tx.state(op.plan.Installation, op.proof)
	op.tx.Outcome.State = state
	if state == msiCleanupPending && code != 3010 && code != 1641 {
		err = op.tx.removeOldMSI(op.plan.Installation, op.proof, cleanupLog)
	}
	op.tx.Outcome.FinishedAt = time.Now().UTC()
	if op.tx.Outcome.State == msiCompleted {
		installerErr = nil
	}
	return errors.Join(installerErr, err, op.tx.saveResult())
}

// Restore resumes the observed application mode after releasing the installation gate.
func (op *Upgrade) Restore() error {
	var restartErr error
	if op.tx.Outcome.State != msiUnconfirmed && !op.tx.Outcome.needsReboot() {
		restartErr = op.tx.resume(op.plan.Installation)
	}
	return errors.Join(restartErr, saveMSIRecovery(op.tx))
}

func prepareMSIUpgrade(op UpgradePlan) (msiTransaction, error) {
	tx := msiTransaction{Token: op.Token, Candidate: op.Candidate, Manifest: op.Manifest, Signature: op.Signature,
		Outcome: msiOutcome{TargetVersion: op.Candidate.Version, State: msiAwaitingResult, ExitCode: -1, StartedAt: time.Now().UTC()}}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return tx, err
	}
	tx.OwnerSID = user.User.Sid.String()
	tx.Before = op.Before
	tx.RestartMode, tx.LogLevel, tx.Namespace = op.RestartMode, op.LogLevel, os.Getenv(launch.EnvNamespace)
	tx.Target, err = msiinstall.ReadPackage(op.Archive)
	if err != nil {
		return tx, err
	}
	installed, err := msiinstall.Inventory(op.Installation)
	if err != nil || len(installed) != 1 {
		return tx, errors.Join(release.ErrMetadata, err)
	}
	for _, product := range installed {
		tx.Old = product
	}
	tx.OldGeneration, err = msiinstall.EnsureGeneration(tx.Old, tx.Token)
	if err != nil {
		return tx, err
	}
	proof, err := tx.verify()
	if err != nil {
		return tx, err
	}
	tx.Desktop, err = msiinstall.HasDesktop(tx.Old)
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
