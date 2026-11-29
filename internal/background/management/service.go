package management

import (
	"context"
	"errors"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/serviceswitch"
	"sidravia/internal/installation/userservice"
)

// ServiceRequest describes an explicit service action. Login startup is
// managed separately unless a mode change has to migrate an existing intent.
type ServiceRequest struct {
	Action           string
	OwnerPID         int
	InterruptSession bool
	LogLevel         string
}

var ErrInvalidServiceRequest = errors.New("invalid service action")

// ServiceResponse is the versioned manager process receipt. It identifies
// the confirmed service by PID without returning its IPC credentials.
type ServiceResponse struct {
	Version   int                      `json:"version"`
	OK        bool                     `json:"ok"`
	Code      string                   `json:"code"`
	State     userservice.ServiceState `json:"userService"`
	DaemonPID int                      `json:"daemonPid,omitempty"`
}

type ServiceResult struct {
	State     userservice.ServiceState
	Confirmed daemonctl.DesktopBootstrapResult
}

// RunService is shared by user-facing clients and the manager executable.
func RunService(ctx context.Context, identity daemonctl.Identity, request ServiceRequest) (ServiceResult, error) {
	var result ServiceResult
	if request.OwnerPID < 0 || (request.OwnerPID != 0 && request.Action != "release") ||
		(request.InterruptSession && request.Action != "takeover" && request.Action != "release") ||
		(request.LogLevel != "" && request.Action != "restart") {
		return result, ErrInvalidServiceRequest
	}
	switch request.LogLevel {
	case "", "info", "debug", "trace":
	default:
		return result, ErrInvalidServiceRequest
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
		err = ErrInvalidServiceRequest
	}
	return result, err
}

// StartApplication is the login handler's application-managed start. A pending
// or active user service continues to be governed by its own enablement.
func StartApplication(identity daemonctl.Identity, level string) (daemonctl.StartOutcome, error) {
	if registered, err := daemonctl.HasService(); err != nil || registered {
		if err != nil {
			return "", err
		}
		return "", daemonctl.ErrModeConflict
	}
	return daemonctl.EnsureHeadless(identity, level)
}
