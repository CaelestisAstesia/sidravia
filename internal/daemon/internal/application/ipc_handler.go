package application

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	launchcontract "sidravia/internal/background/launch"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/ipc/contract"
)

type openCoordinator func(uint32) (alive func() bool, close func(), err error)

type ipcDispatcher struct {
	application    *Application
	options        launchcontract.Options
	open           openCoordinator
	productVersion string
	buildID        string
	memberContext  context.Context
	cancelMembers  context.CancelFunc

	mu               sync.RWMutex // held through admission and execution; precedes application.operationMu
	state            maintenanceState
	restoreAvailable bool
	advancedRecovery advancedRecoveryChoices
	alive            func() bool
	closeOwner       func()
	closed           bool
}

func newIPCDispatcher(application *Application, productVersion, buildID string, options launchcontract.Options, open openCoordinator) *ipcDispatcher {
	dispatcher := &ipcDispatcher{
		application:      application,
		options:          options,
		open:             open,
		restoreAvailable: options.SkipAutoLogin && !options.OwnedByWindowsService(),
		productVersion:   productVersion, buildID: buildID,
	}
	if options.SessionMode == contract.SessionMulti {
		dispatcher.memberContext, dispatcher.cancelMembers = context.WithCancel(context.Background())
		if options.SkipAutoLogin {
			dispatcher.advancedRecovery.excluded = make(map[connectionconfig.ID]bool)
		}
	}
	return dispatcher
}

// memberOperation transfers an advanced configuration request to the daemon
// after dispatch. Disconnect can lose its receipt, but explicit down and daemon
// shutdown still cancel work through their existing ownership boundaries.
func (dispatcher *ipcDispatcher) memberOperation() (context.Context, context.CancelFunc) {
	return context.WithTimeout(dispatcher.memberContext, 30*time.Second)
}

func (dispatcher *ipcDispatcher) cancelMemberOperations() {
	if dispatcher.cancelMembers != nil {
		dispatcher.cancelMembers()
	}
}

func (dispatcher *ipcDispatcher) dispatch(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	switch method {
	case contract.MethodSessionBusinessGet:
		return dispatchBusiness(dispatcher.application, ctx, method, payload)
	case contract.MethodDiagnosticsExport:
		return dispatchDiagnosticsExport(dispatcher.application, dispatcher.productVersion, dispatcher.buildID, ctx, method, payload)
	case contract.MethodOrdinaryAutomationGet, contract.MethodOrdinaryAutomationUpdate:
		return dispatcher.application.handleOrdinaryAutomation(ctx, method, payload)
	case contract.MethodDaemonIssues:
		return dispatcher.application.readIssues(ctx, payload)
	case contract.MethodDaemonStatus:
		return dispatchStatus(dispatcher.productVersion, dispatcher.buildID, dispatcher.options, ctx, method, payload)
	case contract.MethodDaemonStop:
		data, err := dispatchDaemon(ctx, method, payload)
		if err == nil {
			noteRecoveryChoice(ctx, "")
		}
		return data, err
	case contract.MethodSessionForConfiguration:
		req, err := contract.DecodeConfigurationIDPayload(payload)
		id := connectionconfig.ID(req.ConfigurationID)
		if err != nil || !id.Valid() {
			return nil, invalidArgumentError()
		}
		snapshot, err := dispatcher.application.configurationSession(ctx, id)
		if err != nil {
			return nil, sessionError(err)
		}
		return encodeSessionResult(snapshot)
	case contract.MethodSessionStopConfiguration:
		request, err := contract.DecodeConfigurationIDPayload(payload)
		if err != nil || !connectionconfig.ID(request.ConfigurationID).Valid() {
			return nil, invalidArgumentError()
		}
		id := connectionconfig.ID(request.ConfigurationID)
		result, err := dispatcher.application.stopConfiguration(ctx, id)
		if err != nil {
			return nil, sessionError(err)
		}
		data, err := json.Marshal(result)
		if err != nil {
			return nil, sessionError(err)
		}
		return data, nil
	case contract.MethodSessionStartOneShot,
		contract.MethodSessionStartConfiguration,
		contract.MethodSessionStop,
		contract.MethodSessionEnsureRunning,
		contract.MethodSessionRestart,
		contract.MethodSessionRemove,
		contract.MethodSessionGet,
		contract.MethodSessionList:
		return dispatchSession(dispatcher.application, ctx, method, payload)
	case contract.MethodConfigurationGetOverride, contract.MethodConfigurationValidateOverride:
		return dispatcher.application.handleConfigurationOverride(ctx, method, payload)
	case contract.MethodConfigurationList,
		contract.MethodConfigurationGet,
		contract.MethodConfigurationCreate,
		contract.MethodConfigurationUpdate,
		contract.MethodConfigurationSetPassword,
		contract.MethodConfigurationRemove:
		return dispatchConfiguration(dispatcher.application, ctx, method, payload)
	case contract.MethodNetworkInterfaces:
		return dispatchNetwork(dispatcher.application, ctx, method, payload)
	case contract.MethodProfileList:
		return dispatchProfile(dispatcher.application, ctx, method, payload)
	default:
		return nil, &contract.Error{
			Code:    contract.ErrorCodeUnknownMethod,
			Message: "unsupported method",
		}
	}
}
