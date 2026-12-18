package application

import (
	"context"
	"errors"
	"slices"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/daemon/internal/supervisor"
	"sidravia/internal/ipc/contract"
)

// Each target owns an ordered queue. A stop cancels every earlier start,
// including starts that have not yet acquired the target. Later requests
// retain their own order. Empty queues are removed when the last owner leaves.
type targetOperation struct {
	cancelStart context.CancelFunc
	ready       chan struct{}
}

type targetAction int

const (
	manageTarget targetAction = iota
	startTarget
	stopTarget
)

func (app *Application) lockTarget(ctx context.Context, id connectionconfig.ID, sid session.AuthenticationSessionID, action targetAction) (context.Context, func(), error) {
	if !app.multiSession {
		app.operationMu.Lock()
		if err := ctx.Err(); err != nil {
			app.operationMu.Unlock()
			return ctx, nil, err
		}
		if action == stopTarget && sid == "" {
			noteRecoveryChoice(ctx, id)
		}
		return ctx, app.operationMu.Unlock, nil
	}
	if sid != "" {
		snapshot, err := app.supervisor.Get(ctx, sid)
		if err != nil {
			return ctx, nil, err
		}
		id = snapshot.ConfigurationID
	}
	key := string(id)
	if key == "" {
		key = "session:" + string(sid)
	}
	lane, cancel := context.WithCancel(ctx)
	entry := &targetOperation{ready: make(chan struct{})}
	if action == startTarget {
		entry.cancelStart = cancel
	}
	app.targetMu.Lock()
	if err := lane.Err(); err != nil {
		app.targetMu.Unlock()
		cancel()
		return ctx, nil, err
	}
	if app.operations == nil {
		app.operations = make(map[string][]*targetOperation)
	}
	queue := app.operations[key]
	if action == stopTarget {
		// Stopping a configuration accepts the intent even if no Session exists.
		// Publish it before a queued recovery start observes its cancellation.
		if sid == "" {
			noteRecoveryChoice(ctx, id)
		}
		for _, prior := range queue {
			if prior.cancelStart != nil {
				prior.cancelStart()
			}
		}
	}
	app.operations[key] = append(queue, entry)
	if len(queue) == 0 {
		close(entry.ready)
	}
	app.targetMu.Unlock()

	release := func() {
		cancel()
		app.targetMu.Lock()
		defer app.targetMu.Unlock()
		queue := app.operations[key]
		index := slices.Index(queue, entry)
		queue = slices.Delete(queue, index, index+1)
		if len(queue) == 0 {
			delete(app.operations, key)
			return
		}
		app.operations[key] = queue
		if index == 0 {
			close(queue[0].ready)
		}
	}
	select {
	case <-lane.Done():
	case <-entry.ready:
	}
	if err := lane.Err(); err != nil {
		release()
		return ctx, nil, err
	}
	return lane, release, nil
}

// Catalog mutations publish configuration fields, versions and credential
// metadata coherently for readers, and serialize with starts of their target.
func (app *Application) lockConfigurationWrite(ctx context.Context, id connectionconfig.ID) (context.Context, func(), error) {
	lane, release, err := app.lockTarget(ctx, id, "", manageTarget)
	if err != nil || !app.multiSession {
		return lane, release, err
	}
	app.operationMu.Lock()
	return lane, func() { app.operationMu.Unlock(); release() }, nil
}

func (app *Application) sessionForID(id connectionconfig.ID) session.AuthenticationSessionID {
	app.sessionIndexMu.Lock()
	defer app.sessionIndexMu.Unlock()
	return app.sessionsByConfig[id]
}
func (app *Application) cleanupRequired(id session.AuthenticationSessionID) bool {
	app.sessionIndexMu.Lock()
	defer app.sessionIndexMu.Unlock()
	return app.invalidSessions[id]
}

func (app *Application) stopConfiguration(ctx context.Context, id connectionconfig.ID) (contract.ConfigurationStopResult, error) {
	ctx, unlock, err := app.lockTarget(ctx, id, "", stopTarget)
	if err != nil {
		return contract.ConfigurationStopResult{}, err
	}
	defer unlock()
	sid := app.sessionForID(id)
	result := contract.ConfigurationStopResult{ConfigurationID: string(id), SessionID: string(sid), Outcome: "already_stopped"}
	if sid == "" {
		return result, nil
	}
	stopped, err := app.supervisor.EnsureStopped(ctx, sid)
	if errors.Is(err, supervisor.ErrSessionNotFound) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if stopped {
		result.Outcome = "stopped"
	}
	return result, nil
}

func (app *Application) configurationSession(ctx context.Context, id connectionconfig.ID) (session.Snapshot, error) {
	ctx, unlock, err := app.lockTarget(ctx, id, "", manageTarget)
	if err != nil {
		return session.Snapshot{}, err
	}
	defer unlock()
	sid := app.sessionForID(id)
	if sid != "" {
		return app.supervisor.Get(ctx, sid)
	}
	exists, err := app.catalog.HasRecord(ctx, id)
	if err != nil {
		return session.Snapshot{}, err
	}
	if !exists {
		return session.Snapshot{}, NewResolutionFailure(ConfigurationNotFound, nil)
	}
	return session.Snapshot{}, supervisor.ErrSessionNotFound
}
