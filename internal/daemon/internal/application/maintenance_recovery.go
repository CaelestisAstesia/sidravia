package application

import (
	"context"
	"encoding/json"
	"sync"

	"sidravia/internal/background/maintenance"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/installation/change"
	"sidravia/internal/ipc/contract"
)

// Recovery choices live only in the newly launched generation. This lock is
// held only for map operations; ordinary target lanes remain independent.
type advancedRecoveryChoices struct {
	mu       sync.Mutex
	excluded map[connectionconfig.ID]bool
}

// A handler observes a user's choice only after validating the request.
type recoveryChoiceKey struct{}
type recoveryChoice func(context.Context, connectionconfig.ID, session.AuthenticationSessionID)

func noteRecoveryChoice(ctx context.Context, id connectionconfig.ID, sessionID session.AuthenticationSessionID) {
	if observe, ok := ctx.Value(recoveryChoiceKey{}).(recoveryChoice); ok {
		observe(ctx, id, sessionID)
	}
}

func (dispatcher *ipcDispatcher) observeAdvancedRecoveryChoice(ctx context.Context, id connectionconfig.ID, sessionID session.AuthenticationSessionID) {
	if sessionID != "" {
		snapshot, err := dispatcher.application.supervisor.Get(ctx, sessionID)
		if err != nil || !snapshot.ConfigurationID.Valid() {
			return
		}
		id = snapshot.ConfigurationID
	}
	choices := &dispatcher.advancedRecovery
	choices.mu.Lock()
	defer choices.mu.Unlock()
	if choices.excluded != nil {
		choices.excluded[id] = true
	}
}

func (dispatcher *ipcDispatcher) resumeAdvancedSessions(ctx context.Context, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	var input contract.UpdateResumePayload
	if jsondoc.DecodeStrict(payload, &input) != nil || !change.ValidID(input.OperationID) ||
		input.ConfigurationID != "" || len(input.ConfigurationIDs) == 0 || !maintenance.ValidConfigurationIDs(input.ConfigurationIDs) ||
		(dispatcher.options.MSIRecoveryOperation != "" && input.OperationID != dispatcher.options.MSIRecoveryOperation) {
		return maintenanceFailure(contract.ErrorCodeMaintenance)
	}
	dispatcher.mu.Lock()
	if ctx.Err() != nil || dispatcher.closed || !dispatcher.restoreAvailable || dispatcher.state.Status().Phase != "idle" {
		dispatcher.mu.Unlock()
		return maintenanceFailure(contract.ErrorCodeMaintenance)
	}
	dispatcher.restoreAvailable = false
	dispatcher.mu.Unlock()

	// Keep the batch attached to this daemon rather than to its IPC connection.
	// Live users retain their own target lanes during the batch.
	operation, cancel := dispatcher.memberOperation()
	defer cancel()
	choices := &dispatcher.advancedRecovery
	defer func() {
		choices.mu.Lock()
		choices.excluded = nil
		choices.mu.Unlock()
	}()
	result := contract.UpdateSessionRecoveryResult{Sessions: make([]contract.UpdateSessionRecovery, len(input.ConfigurationIDs))}
	var members sync.WaitGroup
	for index, id := range input.ConfigurationIDs {
		members.Go(func() {
			result.Sessions[index] = dispatcher.restoreAdvancedMember(operation, connectionconfig.ID(id))
		})
	}
	members.Wait()
	data, err := json.Marshal(result)
	if err != nil {
		return maintenanceFailure(contract.ErrorCodeInternalError)
	}
	return data, nil
}

func (dispatcher *ipcDispatcher) restoreAdvancedMember(ctx context.Context, id connectionconfig.ID) contract.UpdateSessionRecovery {
	row := contract.UpdateSessionRecovery{ConfigurationID: string(id)}
	dispatcher.mu.RLock()
	defer dispatcher.mu.RUnlock()
	if dispatcher.closed || dispatcher.state.Status().Phase != "idle" {
		row.ErrorCode = contract.ErrorCodeMaintenance
		return row
	}
	app := dispatcher.application
	lane, release, err := app.lockTarget(ctx, id, "", startTarget)
	if err != nil {
		row.ErrorCode = sessionError(err).Code
		if dispatcher.advancedRecovery.supersedes(id) {
			row.ErrorCode = contract.ErrorCodeRecoverySuperseded
		}
		return row
	}
	defer release()
	if dispatcher.advancedRecovery.supersedes(id) {
		row.ErrorCode = contract.ErrorCodeRecoverySuperseded
		return row
	}
	started, err := app.startConfigurationAuthentication(lane, id)
	if err != nil {
		row.ErrorCode = sessionError(err).Code
	} else {
		row.SessionID = string(started.SessionID)
	}
	return row
}

func (choices *advancedRecoveryChoices) supersedes(id connectionconfig.ID) bool {
	choices.mu.Lock()
	defer choices.mu.Unlock()
	return choices.excluded[""] || choices.excluded[id]
}
