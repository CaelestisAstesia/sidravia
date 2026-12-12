package serviceswitch

import (
	"context"
	"errors"
	"os"
	"testing"

	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/msi"
	"sidravia/internal/installation/userservice"
)

func TestMachineServiceState(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      winservice.Status
		cause, want error
		known       bool
		pid         int
	}{
		{"running", winservice.Status{State: winservice.StateRunning, PID: 73}, nil, nil, true, 73},
		{"timeout-then-stopped", winservice.Status{State: winservice.StateStopped}, context.DeadlineExceeded, context.DeadlineExceeded, true, 0},
		{"timeout-still-running", winservice.Status{State: winservice.StateRunning, PID: 73}, context.DeadlineExceeded, context.DeadlineExceeded, true, 73},
		{"pending", winservice.Status{State: winservice.StateStopPending}, nil, userservice.ErrServiceConflict, false, 0},
		{"no-pid", winservice.Status{State: winservice.StateRunning}, nil, userservice.ErrServiceConflict, false, 0},
		{"denied", winservice.Status{}, winservice.ErrAccessDenied, os.ErrPermission, false, 0},
		{"foreign", winservice.Status{}, msi.ErrMachineOwnerMismatch, userservice.ErrServiceConflict, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, err := machineServiceState("installation", tc.status, tc.cause)
			if !errors.Is(err, tc.want) || tc.cause != nil && !errors.Is(err, tc.cause) || !state.Supported || state.RegistrationKnown != tc.known || state.Registered != tc.known || state.Running != (tc.pid != 0) || state.MainPID != tc.pid {
				t.Fatalf("state=%+v err=%v", state, err)
			}
		})
	}
}
