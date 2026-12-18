package application

import (
	"context"
	"encoding/json"
	"os"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/ipc/contract"
)

func dispatchStatus(productVersion string, buildID string, options launchcontract.Options, ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	pid := os.Getpid()
	ownerPID := (*int)(nil)
	if options.Mode == launchcontract.ModeDesktop {
		owner := options.DesktopOwnerPID
		ownerPID = &owner
	}

	if method != contract.MethodDaemonStatus {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeUnknownMethod,
			Message: "unsupported method",
		}
	}
	// daemon.status is strictly read-only and accepts only the canonical
	// empty JSON object. null, unknown fields and trailing data are rejected.
	if err := contract.DecodeEmptyPayload(payload); err != nil {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeInvalidArgument,
			Message: "malformed daemon payload",
		}
	}

	mode := string(options.Mode)
	if options.OwnedByWindowsService() {
		mode = contract.DaemonModeWindowsService
	}
	result, err := contract.MarshalStatusResult(contract.StatusResult{
		SessionMode:       options.SessionMode,
		ProductVersion:    productVersion,
		BuildID:           buildID,
		PID:               pid,
		Status:            "running",
		Mode:              mode,
		DesktopOwnerPID:   ownerPID,
		DesktopOwnerStart: options.DesktopOwnerStart,
		LogLevel:          options.LogLevel,
	})
	if err != nil {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeMalformed,
			Message: "failed to marshal status result",
		}
	}
	return result, nil
}
