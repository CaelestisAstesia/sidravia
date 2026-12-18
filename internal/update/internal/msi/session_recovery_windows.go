//go:build windows

package msi

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/release"
)

const (
	recoverySessionsClaimed     = "restoring_sessions"
	recoverySessionsUnconfirmed = "sessions_unconfirmed"
)

// Recovery is intentionally claimed before launching. If the worker is
// interrupted, a later invocation cannot replay the old intent over user actions.
func (tx *msiTransaction) resumeSavedSessions(identity daemonctl.Identity, target layout.Layout) error {
	if tx.Outcome.Recovery == recoverySessionsClaimed {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		return errors.New("MSI session recovery was interrupted and cannot be replayed")
	}
	intent := tx.RecoveryIntent
	ids, valid := intent.Configurations()
	if !valid {
		return release.ErrMetadata
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tx.Outcome.Sessions = make([]sessionRecoveryOutcome, len(ids))
	for i, id := range ids {
		tx.Outcome.Sessions[i] = sessionRecoveryOutcome{ConfigurationID: id, Dispatch: "unconfirmed"}
	}
	tx.Outcome.InterruptedOneShot = intent.InterruptedOneShot
	probe, err := daemonctl.ProbeApplicationAt(ctx, identity, target)
	if err != nil {
		return err
	}
	if probe.State != daemonctl.ProbeStopped {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		if probe.State == daemonctl.ProbeReachable {
			for i := range tx.Outcome.Sessions {
				tx.Outcome.Sessions[i].Dispatch = "superseded"
			}
		}
		return errors.New("another daemon generation took ownership before MSI session recovery")
	}
	if err := startgate.CheckSessionRecovery(ctx, target, tx.Token); err != nil {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		return err
	}
	tx.Outcome.Recovery = recoverySessionsClaimed
	if err := saveMSIRecovery(*tx); err != nil {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		return err
	}
	info, err := tx.startRecoveryDaemon(ctx, identity, target, probe)
	if err != nil {
		tx.Outcome.Recovery = recoverySessionsUnconfirmed
		return err
	}
	tx.Outcome.Recovery = "confirmed"
	if len(ids) == 0 {
		return nil
	}
	peer, err := daemonctl.Connect(ctx, identity, info)
	if err != nil {
		return err
	}
	defer peer.Close()
	request := contract.UpdateResumePayload{
		OperationID: tx.Token, ConfigurationID: intent.ConfigurationID, ConfigurationIDs: intent.ConfigurationIDs,
	}
	if err := tx.resumeConfigurations(ctx, peer, request); err != nil {
		return err
	}
	return observeRecoveredSessions(ctx, peer, tx.Outcome.Sessions)
}

func (tx *msiTransaction) startRecoveryDaemon(ctx context.Context, identity daemonctl.Identity, target layout.Layout, before daemonctl.ProbeResult) (contract.RuntimeInfo, error) {
	if tx.RestartMode == "headless" {
		tx.Outcome.RestartRequestedAt = time.Now().UTC()
		info, err := daemonctl.StartInstalledHeadlessForRecovery(ctx, identity, tx.LogLevel, tx.RecoveryIntent.SessionMode, tx.Token, target)
		if err == nil {
			tx.Outcome.RestartPID = info.PID
		}
		return info, err
	}
	if err := restartMSI(target.ExecutableDirectory, tx.RestartMode, tx.LogLevel, tx.Token, tx.RecoveryIntent.Visible, &tx.Outcome); err != nil {
		return contract.RuntimeInfo{}, err
	}
	// A desktop bootstrap may hand control to an already launched user
	// instance. Only the GUI we started is eligible to own this recovery.
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		probe, err := daemonctl.ProbeApplicationAt(wait, identity, target)
		if err != nil {
			return contract.RuntimeInfo{}, err
		}
		if probe.State == daemonctl.ProbeReachable && probe.Status != nil {
			if probe.Status.Mode != "desktop" || probe.Status.DesktopOwnerPID == nil ||
				*probe.Status.DesktopOwnerPID != tx.Outcome.RestartPID {
				return contract.RuntimeInfo{}, daemonctl.ErrModeConflict
			}
			return probe.Info, nil
		}
		if probe.IncompatibleAfterLaunch(before) || probe.State == daemonctl.ProbeMalformed {
			return contract.RuntimeInfo{}, daemonctl.ErrIncompatibleGeneration
		}
		select {
		case <-wait.Done():
			return contract.RuntimeInfo{}, wait.Err()
		case <-ticker.C:
		}
	}
}

func (tx *msiTransaction) resumeConfigurations(ctx context.Context, peer daemonctl.Client, request contract.UpdateResumePayload) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	response, err := peer.Call(ctx, contract.MethodUpdateResume, payload)
	if err != nil {
		return err
	}
	members := tx.Outcome.Sessions
	if !response.OK {
		if response.Error == nil {
			return release.ErrMetadata
		}
		for i := range members {
			members[i].Dispatch = "rejected"
			members[i].ErrorCode = response.Error.Code
		}
		return nil
	}
	if request.ConfigurationID != "" {
		started, err := contract.DecodeSessionStartResult(response.Result)
		if err != nil || started.Session.ConfigurationID != members[0].ConfigurationID {
			return release.ErrMetadata
		}
		members[0].SessionID = started.Session.AuthenticationSessionID
		members[0].Dispatch = "accepted"
		return nil
	}
	var result contract.UpdateSessionRecoveryResult
	if err := jsondoc.DecodeStrict(response.Result, &result); err != nil || len(result.Sessions) != len(members) {
		return release.ErrMetadata
	}
	for i, row := range result.Sessions {
		if row.ConfigurationID != members[i].ConfigurationID || (row.SessionID == "") == (row.ErrorCode == "") {
			return release.ErrMetadata
		}
	}
	for i, row := range result.Sessions {
		members[i].SessionID, members[i].ErrorCode = row.SessionID, row.ErrorCode
		switch {
		case row.ErrorCode == contract.ErrorCodeRecoverySuperseded:
			members[i].Dispatch = "superseded"
		case row.ErrorCode != "":
			members[i].Dispatch = "rejected"
		default:
			members[i].Dispatch = "accepted"
		}
	}
	return nil
}

// Authentication is an observation, never inferred from a successful launch.
// Waiting for the configured interface is a valid live session, not a failure.
func observeRecoveredSessions(ctx context.Context, peer daemonctl.Client, members []sessionRecoveryOutcome) error {
	hasAccepted := false
	for _, member := range members {
		hasAccepted = hasAccepted || member.Dispatch == "accepted"
	}
	if !hasAccepted {
		return nil
	}
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		response, err := peer.Call(wait, contract.MethodSessionList, json.RawMessage("{}"))
		if err != nil {
			if wait.Err() != nil {
				return nil
			}
			return err
		}
		if !response.OK {
			return daemonctl.ErrConnectionUnavailable
		}
		view, err := contract.DecodeSessionListResult(response.Result)
		if err != nil {
			return err
		}
		pending := false
		for i := range members {
			member := &members[i]
			if member.Dispatch != "accepted" {
				continue
			}
			member.Authentication = "unconfirmed"
			for _, session := range view.Sessions {
				if session.AuthenticationSessionID != member.SessionID || session.ConfigurationID != member.ConfigurationID {
					continue
				}
				member.Authentication = session.State
				if session.LastAuthenticationFailure != nil {
					member.ErrorCode = session.LastAuthenticationFailure.Code
				} else {
					member.ErrorCode = ""
				}
				break
			}
			pending = pending || member.Authentication == "authenticating"
		}
		if !pending {
			return nil
		}
		select {
		case <-wait.Done():
			return nil
		case <-ticker.C:
		}
	}
}
