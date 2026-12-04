//go:build windows

package msi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/release"
)

func saveMSIRecovery(tx msiTransaction) error {
	// The caller holds the MSI operation lock. The installation gate must be
	// available while the newly started desktop checks permission to start.
	current, exists, err := loadMSITransaction(context.Background())
	if err != nil {
		return err
	}
	if !exists || current.Target != tx.Target || !current.Outcome.StartedAt.Equal(tx.Outcome.StartedAt) {
		return errors.New("MSI recovery receipt changed")
	}
	current.Outcome.Recovery = tx.Outcome.Recovery
	current.Outcome.RestartRequestedAt = tx.Outcome.RestartRequestedAt
	current.Outcome.RestartPID = tx.Outcome.RestartPID
	current.Outcome.Sessions = tx.Outcome.Sessions
	current.Outcome.InterruptedOneShot = tx.Outcome.InterruptedOneShot
	return current.save()
}

func restartMSI(directory, mode, level string, recoveryOperation string, visible bool, outcome *msiOutcome) error {
	var executable string
	var args []string
	switch mode {
	case "":
		outcome.Recovery = "not_requested"
		return nil
	case "desktop":
		executable, args = "Sidravia.exe", []string{"--start-visible"}
		if !visible {
			args[0] = "--start-hidden"
		}
		if recoveryOperation != "" {
			args = append(args, "--skip-auto-login")
		}
	case "headless":
		executable, args = "sidraviactl.exe", []string{"daemon", "start"}
		if level != "" {
			args = append(args, "--log-level", level)
		}
	default:
		return release.ErrMetadata
	}
	child := exec.Command(filepath.Join(directory, executable), args...)
	child.Dir = directory
	if recoveryOperation != "" {
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if !strings.EqualFold(name, launch.EnvMSIRecoveryOperation) {
				child.Env = append(child.Env, entry)
			}
		}
		child.Env = append(child.Env, launch.EnvMSIRecoveryOperation+"="+recoveryOperation)
	}
	if mode == "headless" {
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
	if err := child.Start(); err != nil {
		outcome.Recovery = "failed"
		return err
	}
	outcome.RestartRequestedAt = time.Now().UTC()
	outcome.RestartPID = child.Process.Pid
	outcome.Recovery = "requested"
	if mode == "desktop" {
		return child.Process.Release()
	}
	if err := child.Wait(); err != nil {
		outcome.Recovery = "failed"
		return err
	}
	outcome.Recovery = "confirmed"
	return nil
}

func (tx *msiTransaction) resume(directory string) error {
	if tx.RestartMode == "" {
		tx.Outcome.Recovery = "not_requested"
		return nil
	}
	proof, err := tx.verify()
	if err != nil {
		return err
	}
	identity, product, generation := tx.Before, tx.Old, tx.OldGeneration
	if tx.Outcome.State != msiNotCommitted {
		identity = daemonctl.Identity{ProductVersion: tx.Candidate.Version, BuildID: proof.BuildID()}
		product, generation = tx.Target, tx.Token
	}
	if err := verifyMSIGeneration(product, generation); err != nil {
		return err
	}
	ns, err := layout.NewNamespace(tx.Namespace)
	if err != nil {
		return err
	}
	target, err := layout.ResolveTarget(directory, ns)
	if err != nil {
		return err
	}
	if tx.RecoveryIntent != nil {
		return tx.resumeSavedSessions(identity, target)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	probe, err := daemonctl.ProbeApplicationAt(ctx, identity, target)
	cancel()
	if err != nil {
		return err
	}
	if probe.State == daemonctl.ProbeReachable && probe.Status != nil && probe.Status.Mode == tx.RestartMode {
		tx.Outcome.Recovery = "confirmed"
		return nil
	}
	if probe.State != daemonctl.ProbeStopped && probe.State != daemonctl.ProbeUnreachable {
		return errors.New("background mode or generation changed before MSI recovery")
	}
	return restartMSI(directory, tx.RestartMode, tx.LogLevel, "", true, &tx.Outcome)
}

func Recover(ctx context.Context, directory string) (any, error) {
	unlock, err := winmutex.AcquireMSIUpdate()
	if err != nil {
		return nil, err
	}
	defer unlock()
	tx, reconcileErr := reconcileMSI(ctx, directory)
	if tx.Outcome.State == "" {
		return nil, reconcileErr
	}
	if tx.Outcome.State == msiUnconfirmed || tx.Outcome.needsReboot() ||
		tx.Outcome.Recovery == "confirmed" || tx.Outcome.Recovery == "not_requested" || tx.Outcome.Recovery == recoverySessionsUnconfirmed ||
		tx.Namespace != os.Getenv(launch.EnvNamespace) {
		return tx.Outcome, reconcileErr
	}
	restartErr := tx.resume(directory)
	return tx.Outcome, errors.Join(reconcileErr, restartErr, saveMSIRecovery(tx))
}
