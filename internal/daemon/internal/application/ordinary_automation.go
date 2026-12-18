package application

import (
	"context"
	"encoding/json"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/ipc/contract"
)

func (app *Application) handleOrdinaryAutomation(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	if app.multiSession {
		return nil, &contract.Error{Code: contract.ErrorCodeUnknownMethod, Message: "ordinary automation requires an ordinary daemon"}
	}
	app.operationMu.Lock()
	defer app.operationMu.Unlock()
	value := app.catalog.OrdinaryAutomation()
	if method == contract.MethodOrdinaryAutomationGet {
		if contract.DecodeEmptyPayload(payload) != nil {
			return nil, invalidArgumentError()
		}
	} else {
		request, err := contract.DecodeOrdinaryAutomationUpdatePayload(payload)
		if err != nil {
			return nil, invalidArgumentError()
		}
		update := configstore.OrdinaryAutomationUpdate{
			ExpectedVersion: request.ExpectedVersion, AutoLogin: request.AutoLogin, AutoReconnect: request.AutoReconnect,
		}
		if request.SelectedConfigurationID != nil {
			id := connectionconfig.ID(*request.SelectedConfigurationID)
			if !id.Valid() {
				return nil, invalidArgumentError()
			}
			update.SelectedConfigurationID = &id
		}
		value, err = app.catalog.UpdateOrdinaryAutomation(ctx, update, request.AllowInsecureStorage)
		if err != nil {
			return nil, configurationError(err)
		}
		app.setLoginConflict(nil)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, configurationError(err)
	}
	return data, nil
}

func (app *Application) setOrdinaryReconnectPolicy(definition *session.RuntimeDefinition) {
	if app.multiSession {
		return
	}
	initial := app.catalog.OrdinaryAutomation().AutoReconnect
	definition.AutoReconnect = initial
	definition.OrdinaryAutoReconnect = func() bool {
		if app.catalog.HasOrdinaryAutomation() {
			return app.catalog.OrdinaryAutomation().AutoReconnect
		}
		return initial
	}
}
