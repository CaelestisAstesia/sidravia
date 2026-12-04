package application

import (
	"context"

	connectionconfig "sidravia/internal/connection/config"
	config "sidravia/internal/connection/configstore"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/daemon/internal/supervisor"
)

type SessionStartResult struct {
	SessionID session.AuthenticationSessionID
	Snapshot  session.Snapshot
	Outcome   string
}

const (
	SessionStartCreated        = "created"
	SessionStartAlreadyRunning = "already_running"
	SessionStartResumed        = "resumed"
)

func (application *Application) StartConfigurationAuthentication(ctx context.Context, configurationID connectionconfig.ID, expectedVersion ...string) (SessionStartResult, error) {
	ctx, unlock, err := application.lockTarget(ctx, configurationID, "", startTarget)
	if err != nil {
		return SessionStartResult{}, err
	}
	defer unlock()
	if len(expectedVersion) != 0 && expectedVersion[0] != "" {
		version, err := application.catalog.Version(ctx, configurationID)
		if err != nil {
			return SessionStartResult{}, err
		}
		if version != expectedVersion[0] {
			return SessionStartResult{}, config.ErrVersionConflict
		}
	}
	result, err := application.startConfigurationAuthentication(ctx, configurationID)
	if err == nil {
		noteRecoveryChoice(ctx, configurationID)
		if !application.multiSession && application.issues.credential.intent.id == configurationID {
			intent := application.issues.credential.intent
			application.setStartupCredentialIssue(startupCredentialIssue{intent: intent})
		}
	}
	return result, err
}

// Caller holds the target gate through validation and start (operationMu in single mode).
func (application *Application) startConfigurationAuthentication(ctx context.Context, configurationID connectionconfig.ID) (SessionStartResult, error) {
	if application.multiSession {
		cfg, err := application.catalog.Get(ctx, configurationID)
		if err != nil {
			return SessionStartResult{}, NewResolutionFailure(ConfigurationNotFound, err)
		}
		if err := application.supervisor.CheckBinding(cfg.NetworkBindingPolicy); err != nil {
			return SessionStartResult{}, err
		}
	}
	application.sessionIndexMu.Lock()
	existing := application.sessionsByConfig[configurationID]
	application.sessionIndexMu.Unlock()
	if existing != "" && application.cleanupRequired(existing) {
		if err := application.retireConfigurationSession(ctx, configurationID); err != nil {
			return SessionStartResult{}, err
		}
		existing = ""
	}
	if existing != "" {
		before, err := application.supervisor.Get(ctx, existing)
		if err != nil {
			return SessionStartResult{}, err
		}
		if before.State == session.Suspended || before.State == session.Stopping {
			definition, changed, err := application.changedReconnectDefinition(ctx, configurationID, existing)
			if err != nil {
				return SessionStartResult{}, err
			}
			if changed {
				return application.replaceConfigurationSession(ctx, configurationID, definition)
			}
		}
		snapshot, err := application.supervisor.EnsureRunning(ctx, existing)
		if err != nil {
			return SessionStartResult{}, err
		}
		outcome := SessionStartAlreadyRunning
		if before.State == session.Suspended || before.State == session.Stopping {
			outcome = SessionStartResumed
		}
		return SessionStartResult{SessionID: existing, Snapshot: snapshot, Outcome: outcome}, nil
	}
	definition, err := application.authenticationResolver.Resolve(ctx, configurationID, "pending")
	if err != nil {
		return SessionStartResult{}, err
	}

	return application.startResolvedConfiguration(ctx, configurationID, definition)
}

func (application *Application) startResolvedConfiguration(ctx context.Context, configurationID connectionconfig.ID, definition session.RuntimeDefinition) (SessionStartResult, error) {
	application.setOrdinaryReconnectPolicy(&definition)
	sessionID, snapshot, err := application.supervisor.StartResolved(ctx, definition, session.MaintainAuthentication)
	if err != nil {
		return SessionStartResult{}, err
	}

	application.sessionIndexMu.Lock()
	application.sessionsByConfig[configurationID] = sessionID
	application.reconnectByConfig[configurationID] = definition.AutoReconnect
	application.sessionIndexMu.Unlock()

	return SessionStartResult{SessionID: sessionID, Snapshot: snapshot, Outcome: SessionStartCreated}, nil
}

// StartOneShotAuthentication starts an ad hoc session with request-supplied
// credentials and the existing MaintainAuthentication intent. It uses the
// same serialized, single-active admission boundary as persisted starts.
// The session has no Configuration owner; failures leave no new association.
func (application *Application) StartOneShotAuthentication(ctx context.Context, input OneShotAuthenticationInput) (SessionStartResult, error) {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()

	definition, err := application.authenticationResolver.ResolveOneShot(ctx, input, "pending")
	if err != nil {
		return SessionStartResult{}, err
	}

	application.setOrdinaryReconnectPolicy(&definition)
	sessionID, snapshot, err := application.supervisor.StartResolved(ctx, definition, session.MaintainAuthentication)
	if err != nil {
		return SessionStartResult{}, err
	}

	noteRecoveryChoice(ctx, "")
	// One-shot sessions have no Configuration owner and are intentionally not
	// added to sessionsByConfig.
	return SessionStartResult{SessionID: sessionID, Snapshot: snapshot, Outcome: SessionStartCreated}, nil
}

func (application *Application) StopSession(ctx context.Context, sessionID session.AuthenticationSessionID) (session.Snapshot, error) {
	ctx, unlock, err := application.lockTarget(ctx, "", sessionID, stopTarget)
	if err != nil {
		return session.Snapshot{}, err
	}
	defer unlock()
	snapshot, err := application.supervisor.Stop(ctx, sessionID)
	if err == nil {
		application.noteSessionRecoveryChoice(ctx, snapshot.ConfigurationID)
	}
	return snapshot, err
}

func (application *Application) EnsureSessionRunning(ctx context.Context, sessionID session.AuthenticationSessionID) (SessionStartResult, error) {
	ctx, unlock, err := application.lockTarget(ctx, "", sessionID, startTarget)
	if err != nil {
		return SessionStartResult{}, err
	}
	defer unlock()

	if application.cleanupRequired(sessionID) {
		return SessionStartResult{}, supervisor.ErrSessionStateConflict
	}
	before, err := application.supervisor.Get(ctx, sessionID)
	if err != nil {
		return SessionStartResult{}, err
	}
	if before.State == session.Suspended || before.State == session.Stopping {
		if configurationID, ok := application.configurationForSession(sessionID); ok {
			definition, changed, err := application.changedReconnectDefinition(ctx, configurationID, sessionID)
			if err != nil {
				return SessionStartResult{}, err
			}
			if changed {
				result, err := application.replaceConfigurationSession(ctx, configurationID, definition)
				if err == nil {
					noteRecoveryChoice(ctx, configurationID)
				}
				return result, err
			}
		}
	}
	snapshot, err := application.supervisor.EnsureRunning(ctx, sessionID)
	if err != nil {
		return SessionStartResult{}, err
	}
	outcome := SessionStartAlreadyRunning
	if before.State == session.Suspended || before.State == session.Stopping {
		outcome = SessionStartResumed
	}
	application.noteSessionRecoveryChoice(ctx, snapshot.ConfigurationID)
	return SessionStartResult{SessionID: sessionID, Snapshot: snapshot, Outcome: outcome}, nil
}

func (application *Application) RestartSession(ctx context.Context, sessionID session.AuthenticationSessionID) (session.Snapshot, error) {
	ctx, unlock, err := application.lockTarget(ctx, "", sessionID, startTarget)
	if err != nil {
		return session.Snapshot{}, err
	}
	defer unlock()
	if application.cleanupRequired(sessionID) {
		return session.Snapshot{}, supervisor.ErrSessionStateConflict
	}
	if configurationID, ok := application.configurationForSession(sessionID); ok {
		definition, changed, err := application.changedReconnectDefinition(ctx, configurationID, sessionID)
		if err != nil {
			return session.Snapshot{}, err
		}
		if changed {
			result, err := application.replaceConfigurationSession(ctx, configurationID, definition)
			if err == nil {
				noteRecoveryChoice(ctx, configurationID)
			}
			return result.Snapshot, err
		}
	}
	snapshot, err := application.supervisor.Restart(ctx, sessionID)
	if err == nil {
		application.noteSessionRecoveryChoice(ctx, snapshot.ConfigurationID)
	}
	return snapshot, err
}

// configurationForSession resolves the persisted owner while operationMu is held.
func (application *Application) configurationForSession(sessionID session.AuthenticationSessionID) (connectionconfig.ID, bool) {
	application.sessionIndexMu.Lock()
	defer application.sessionIndexMu.Unlock()
	for configurationID, associated := range application.sessionsByConfig {
		if associated == sessionID {
			return configurationID, true
		}
	}
	return "", false
}

// changedReconnectDefinition resolves the replacement before cleanup so a
// catalog or resolver failure leaves the existing Session intact.
// operationMu must be held by the caller.
func (application *Application) changedReconnectDefinition(ctx context.Context, configurationID connectionconfig.ID, currentSessionID session.AuthenticationSessionID) (session.RuntimeDefinition, bool, error) {
	var next bool
	if application.multiSession {
		configuration, err := application.catalog.Get(ctx, configurationID)
		if err != nil {
			return session.RuntimeDefinition{}, false, err
		}
		next = configuration.AutoReconnect
	} else {
		if application.catalog.HasOrdinaryAutomation() {
			return session.RuntimeDefinition{}, false, nil
		}
		next = application.catalog.OrdinaryAutomation().AutoReconnect
	}
	application.sessionIndexMu.Lock()
	associated := application.sessionsByConfig[configurationID]
	reconnect := application.reconnectByConfig[configurationID]
	application.sessionIndexMu.Unlock()
	if associated != currentSessionID || reconnect == next {
		return session.RuntimeDefinition{}, false, nil
	}
	definition, err := application.authenticationResolver.Resolve(ctx, configurationID, "pending")
	if err != nil {
		return session.RuntimeDefinition{}, false, err
	}
	return definition, true, nil
}

// replaceConfigurationSession retires the previous immutable runtime only
// after the replacement definition resolves. A failed start leaves no Session
// association, so a later manual start can retry honestly.
// operationMu must be held by the caller.
func (application *Application) replaceConfigurationSession(ctx context.Context, configurationID connectionconfig.ID, definition session.RuntimeDefinition) (SessionStartResult, error) {
	if err := application.retireConfigurationSession(ctx, configurationID); err != nil {
		return SessionStartResult{}, err
	}
	return application.startResolvedConfiguration(ctx, configurationID, definition)
}

func (application *Application) RemoveSession(ctx context.Context, sessionID session.AuthenticationSessionID) error {
	ctx, unlock, err := application.lockTarget(ctx, "", sessionID, stopTarget)
	if err != nil {
		return err
	}
	defer unlock()
	configurationID, _ := application.configurationForSession(sessionID)
	if err := application.supervisor.Remove(ctx, sessionID); err != nil {
		return err
	}
	application.sessionIndexMu.Lock()
	delete(application.invalidSessions, sessionID)
	for configurationID, associated := range application.sessionsByConfig {
		if associated == sessionID {
			delete(application.sessionsByConfig, configurationID)
			delete(application.reconnectByConfig, configurationID)
		}
	}
	application.sessionIndexMu.Unlock()
	application.noteSessionRecoveryChoice(ctx, configurationID)
	return nil
}

func (application *Application) GetSession(ctx context.Context, sessionID session.AuthenticationSessionID) (session.Snapshot, error) {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	return application.supervisor.Get(ctx, sessionID)
}

func (application *Application) ListSessions(ctx context.Context) ([]session.Snapshot, error) {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	return application.supervisor.List(ctx)
}
