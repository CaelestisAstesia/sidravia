package management

import (
	"context"
	"slices"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/background/serviceswitch"
	"sidravia/internal/installation/userservice"
)

type ServiceResult struct {
	State     userservice.ServiceState
	Confirmed daemonctl.DesktopBootstrapResult
}

// RunService is shared by user-facing clients and the manager executable.
func RunService(ctx context.Context, identity daemonctl.Identity, request servicecommand.Request) (ServiceResult, error) {
	var result ServiceResult
	if !slices.Contains(servicecommand.Actions(), request.Action) {
		return result, servicecommand.ErrInvalidRequest
	}
	if request.OwnerPID < 0 || (request.OwnerPID != 0 && request.Action != "release") ||
		(request.InterruptSession && request.Action != "takeover" && request.Action != "release") ||
		(request.LogLevel != "" && request.Action != "restart") {
		return result, servicecommand.ErrInvalidRequest
	}
	switch request.LogLevel {
	case "", "info", "debug", "trace":
	default:
		return result, servicecommand.ErrInvalidRequest
	}
	var err error
	switch request.Action {
	case "restart":
		result.State, result.Confirmed, err = serviceswitch.RestartService(ctx, identity, request.LogLevel)
	case "register", "unregister", "takeover", "release", "recover", "discard", "discard-damaged":
		result.State, err = serviceswitch.SwitchService(ctx, identity, request.Action, request.OwnerPID, request.InterruptSession)
	case "status", "replace", "start", "stop", "enable", "disable", "linger-on", "linger-off":
		result.State, err = serviceswitch.ServiceOperation(ctx, identity, request.Action)
	default:
		err = servicecommand.ErrInvalidRequest
	}
	return result, err
}
