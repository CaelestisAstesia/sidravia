package application

import (
	"context"
	"errors"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	config "sidravia/internal/connection/configstore"
	"sidravia/internal/daemon/internal/supervisor"
)

// ErrConfigurationSessionInvalidation distinguishes a durable edit from failed cleanup.
var ErrConfigurationSessionInvalidation = errors.New("configuration committed; session cleanup required")

func (application *Application) retireConfigurationSession(ctx context.Context, id connectionconfig.ID) error {
	application.sessionIndexMu.Lock()
	sessionID := application.sessionsByConfig[id]
	application.sessionIndexMu.Unlock()
	if sessionID == "" {
		return nil
	}
	application.sessionIndexMu.Lock()
	application.invalidSessions[sessionID] = true
	application.sessionIndexMu.Unlock()
	// Once persistence commits, caller cancellation must not skip cleanup.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	if err := application.supervisor.Remove(cleanup, sessionID); err != nil && !errors.Is(err, supervisor.ErrSessionNotFound) {
		return errors.Join(ErrConfigurationSessionInvalidation, err)
	}
	application.sessionIndexMu.Lock()
	delete(application.invalidSessions, sessionID)
	delete(application.sessionsByConfig, id)
	delete(application.reconnectByConfig, id)
	application.sessionIndexMu.Unlock()
	return nil
}

func (application *Application) RemoveConfiguration(ctx context.Context, id connectionconfig.ID, expectedVersion string, options ...config.RemoveOptions) error {
	ctx, unlock, err := application.lockConfigurationWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	option := config.RemoveOptions{}
	if len(options) != 0 {
		option = options[0]
	}
	option.KeepOrdinarySelection = !application.multiSession
	if err := application.catalog.Delete(ctx, id, expectedVersion, option); err != nil {
		return err
	}
	noteRecoveryChoice(ctx, id)
	if len(application.issues.conflictIDs) > 0 {
		if err := application.refreshLoginConflict(context.WithoutCancel(ctx)); err != nil {
			return err
		}
	}
	return application.retireConfigurationSession(ctx, id)
}
