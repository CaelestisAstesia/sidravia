//go:build windows

package msi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/installation/layout"
	msiinstall "sidravia/internal/installation/msi"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/ipc/contract"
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

// BindRecoveryIntent runs after the worker has published its transaction and
// before the coordinator is permitted to commit application shutdown.
func BindRecoveryIntent(ctx context.Context, token string, intent maintenance.Intent) error {
	tx, exists, err := loadMSITransaction(ctx)
	if err != nil {
		return err
	}
	if !exists || tx.Token != token || tx.Outcome.State != msiAwaitingResult ||
		tx.RecoveryIntent != nil || intent.Mode != tx.RestartMode || tx.RestartMode == "" {
		return release.ErrMetadata
	}
	ids, ok := intent.Configurations()
	if !ok {
		return release.ErrMetadata
	}
	if len(ids) > 0 {
		// Validate the actual request envelope before stopping the old daemon.
		payload, err := json.Marshal(contract.UpdateResumePayload{
			OperationID: token, ConfigurationID: intent.ConfigurationID, ConfigurationIDs: intent.ConfigurationIDs,
		})
		if err != nil {
			return err
		}
		frame, err := json.Marshal(contract.Request{
			Kind: string(contract.KindRequest), ID: "1", Method: contract.MethodUpdateResume, Payload: payload,
		})
		if err != nil || len(frame) > contract.StateFrameLimit {
			return errors.Join(err, contract.ErrStateFrameLimit)
		}
	}
	tx.RecoveryIntent = &intent
	return tx.save()
}

// ReadRecoveryIntent observes the coordinator's update to this same receipt.
// An aborted handoff may legitimately have never captured an intent.
func (op *Upgrade) ReadRecoveryIntent(proceed bool) error {
	current, exists, err := loadMSITransaction(context.Background())
	if err != nil {
		return err
	}
	if !exists || current.Token != op.tx.Token || current.Outcome.State != msiAwaitingResult ||
		!current.Outcome.StartedAt.Equal(op.tx.Outcome.StartedAt) ||
		proceed && op.tx.RestartMode != "" && current.RecoveryIntent == nil {
		return release.ErrMetadata
	}
	op.tx.RecoveryIntent = current.RecoveryIntent
	return nil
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
func (op *Upgrade) Apply(logger *slog.Logger, installationLog, cleanupLog string) error {
	logger.Info("开始执行 Windows Installer", "event", "msi_install_started")
	code, installerErr := runInstaller("/i", op.plan.Archive, installationLog, "SIDRAVIAINSTALLGENERATION="+op.tx.Token)
	op.tx.Outcome.ExitCode = code
	state, err := op.tx.state(op.plan.Installation, op.proof)
	op.tx.Outcome.State = state
	if state == msiCleanupPending && code != 3010 && code != 1641 {
		logger.Debug("尝试移除升级后仍登记的旧版", "event", "msi_install_phase", "phase", "remove_old_product")
		err = op.tx.removeOldMSI(op.plan.Installation, op.proof, cleanupLog)
	}
	op.tx.Outcome.FinishedAt = time.Now().UTC()
	if op.tx.Outcome.State == msiCompleted {
		installerErr = nil
	}
	resultErr := errors.Join(installerErr, err, op.tx.saveResult())
	fields := []any{"event", "msi_install_finished", "state", op.tx.Outcome.State, "installer_exit_code", code}
	if resultErr != nil {
		logger.Warn("Windows Installer 更新未完成", fields...)
	} else {
		logger.Info("Windows Installer 已返回安装结果", fields...)
	}
	return resultErr
}

// ArmSessionRecovery runs before releasing the installation gate. Explicit
// status or recovery calls never re-arm a consumed or unavailable permit.
func (op *Upgrade) ArmSessionRecovery() error {
	tx := &op.tx
	if tx.RecoveryIntent == nil || tx.Outcome.State == msiUnconfirmed ||
		tx.Outcome.needsReboot() || tx.Outcome.Recovery == "not_requested" {
		return nil
	}
	ns, err := layout.NewNamespace(tx.Namespace)
	if err != nil {
		return err
	}
	target, err := layout.ResolveTarget(op.plan.Installation, ns)
	if err != nil {
		return err
	}
	if err := startgate.ArmSessionRecovery(context.Background(), target, tx.Token); err != nil {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		return errors.Join(err, saveMSIRecovery(*tx))
	}
	return nil
}

// Restore resumes the observed application mode after releasing the installation gate.
func (op *Upgrade) Restore(logger *slog.Logger) error {
	logger.Info("开始核对更新后的后台状态", "event", "msi_recovery_started", "state", op.tx.Outcome.State)
	var restartErr error
	if op.tx.Outcome.State != msiUnconfirmed && !op.tx.Outcome.needsReboot() {
		restartErr = op.tx.resume(op.plan.Installation)
	}
	err := errors.Join(restartErr, saveMSIRecovery(op.tx))
	fields := []any{"event", "msi_recovery_finished", "state", op.tx.Outcome.State, "recovery", op.tx.Outcome.Recovery}
	if err != nil {
		logger.Warn("MSI 更新后的后台状态未确认", fields...)
	} else {
		logger.Info("MSI 更新后的后台检查已结束", fields...)
	}
	return err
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
	tx.OldGeneration, err = msiinstall.EnsureGeneration(tx.Old, tx.Token)
	if err != nil {
		return tx, err
	}
	if state, err := tx.state(op.Installation, proof); err != nil || state != msiNotCommitted {
		return tx, errors.Join(release.ErrMetadata, err)
	}

	return tx, nil
}
