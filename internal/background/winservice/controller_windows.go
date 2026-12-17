package winservice

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/installation/msi"
)

var (
	ErrNotFound     = errors.New("Windows service is not registered")
	ErrAccessDenied = errors.New("Windows service access denied")
	ErrTransition   = errors.New("Windows service is in an incompatible state")
	ErrStartFailed  = errors.New("Windows service did not reach running")
	ErrInvalidName  = errors.New("invalid Windows service name")
)

const (
	controlTimeout      = 30 * time.Second
	controlPollInterval = 50 * time.Millisecond
)

type State uint32

const (
	StateStopped         State = windows.SERVICE_STOPPED
	StateStartPending    State = windows.SERVICE_START_PENDING
	StateStopPending     State = windows.SERVICE_STOP_PENDING
	StateRunning         State = windows.SERVICE_RUNNING
	StateContinuePending State = windows.SERVICE_CONTINUE_PENDING
	StatePausePending    State = windows.SERVICE_PAUSE_PENDING
	StatePaused          State = windows.SERVICE_PAUSED
)

// Status contains the most recent state reported to the SCM. PID is zero when
// the documented status does not identify an active process.
type Status struct {
	Automatic               bool
	State                   State
	PID                     uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
}

// Controller operates on one service on the local machine. The caller supplies
// the trusted service name established by its installation or configuration.
type Controller struct {
	name       []uint16
	executable string
}

func NewController(serviceName string) (Controller, error) {
	name, err := windows.UTF16FromString(serviceName)
	// Windows permits service names of up to 256 UTF-16 code units, excluding
	// the terminator. A slash has separate meaning in SCM syntax.
	if err != nil || strings.TrimSpace(serviceName) == "" || len(name) > 257 ||
		strings.ContainsAny(serviceName, "/\\") {
		return Controller{}, ErrInvalidName
	}
	return Controller{name: name}, nil
}

// NewInstalledController targets the fixed Windows service. Its caller must
// first verify the machine MSI owning executable. Each operation checks the
// current operator and SCM configuration on its own newly opened handle.
func NewInstalledController(executable string) (Controller, error) {
	if !filepath.IsAbs(executable) || len(filepath.VolumeName(executable)) != 2 ||
		filepath.Clean(executable) != executable || strings.ContainsRune(executable, 0) ||
		!strings.EqualFold(filepath.Base(executable), "sidraviad.exe") {
		return Controller{}, msi.ErrMachineOwnerMismatch
	}
	c, err := NewController(serviceName)
	c.executable = executable
	return c, err
}

// Status observes the service without starting, stopping, or configuring it.
func (c Controller) Status(ctx context.Context) (status Status, err error) {
	manager, err := c.connect(ctx)
	if err != nil {
		return status, err
	}
	defer closeSCMHandle(manager, &err)
	service, automatic, err := c.open(ctx, manager, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return status, err
	}
	defer closeSCMHandle(service, &err)
	defer func() { status.Automatic = automatic }()
	return querySCMStatus(ctx, service)
}

// Start waits until the SCM reports Running. startedHere records whether
// StartService acknowledged this invocation, even if later observation fails.
// A synchronous SCM call may outlast ctx. On an uncertain result, observe the
// service again before retrying. Cancellation cannot revoke a submitted action.
func (c Controller) Start(ctx context.Context) (status Status, startedHere bool, err error) {
	return c.change(ctx, true)
}

// Stop addresses the service registration and waits until SCM reports Stopped.
// submittedHere records whether ControlService acknowledged this invocation.
// It does not certify that a particular process generation has exited.
func (c Controller) Stop(ctx context.Context) (status Status, submittedHere bool, err error) {
	return c.change(ctx, false)
}

func (c Controller) change(ctx context.Context, start bool) (status Status, submitted bool, err error) {
	if ctx == nil {
		return status, false, errors.New("Windows service operation requires a context")
	}
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()

	var rights uint32 = windows.SERVICE_STOP
	target, pending := StateStopped, StateStopPending
	if start {
		rights = windows.SERVICE_START
		target, pending = StateRunning, StateStartPending
	}
	manager, err := c.connect(ctx)
	if err != nil {
		return status, false, err
	}
	defer closeSCMHandle(manager, &err)
	// Authorize the explicit action even when the observed state already matches.
	service, automatic, err := c.open(ctx, manager, rights|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return status, false, err
	}
	defer closeSCMHandle(service, &err)
	defer func() { status.Automatic = automatic }()
	status, err = querySCMStatus(ctx, service)
	if err != nil || status.State == target {
		return status, false, err
	}
	if status.State == pending {
		result, err := waitForSCMState(ctx, service, status, target, 0)
		return result, false, err
	}

	if (start && status.State != StateStopped) || (!start && status.State != StateRunning && status.State != StatePaused) {
		return status, false, ErrTransition
	}
	if err := ctx.Err(); err != nil {
		return status, false, err
	}
	var actionErr error
	if start {
		actionErr = windows.StartService(service, 0, nil)
	} else {
		var native windows.SERVICE_STATUS
		actionErr = windows.ControlService(service, windows.SERVICE_CONTROL_STOP, &native)
	}
	if actionErr != nil {
		if !((start && errors.Is(actionErr, windows.ERROR_SERVICE_ALREADY_RUNNING)) ||
			(!start && (errors.Is(actionErr, windows.ERROR_SERVICE_NOT_ACTIVE) ||
				errors.Is(actionErr, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL)))) {
			return status, false, classifySCMError("submit SCM action", actionErr)
		}
		current, queryErr := querySCMStatus(ctx, service)
		if queryErr != nil {
			return status, false, errors.Join(queryErr, actionErr)
		}
		if current.State != pending && current.State != target {
			return current, false, errors.Join(ErrTransition, actionErr)
		}
		result, err := waitForSCMState(ctx, service, current, target, status.PID)
		return result, false, err
	}

	current, err := querySCMStatus(ctx, service)
	if err != nil {
		return status, true, err
	}
	result, err := waitForSCMState(ctx, service, current, target, status.PID)
	return result, true, err
}

func waitForSCMState(ctx context.Context, query windows.Handle, current Status, target State, stoppedPID uint32) (Status, error) {
	ticker := time.NewTicker(controlPollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return current, err
		}
		if current.State == target {
			return current, nil
		}
		if target == StateRunning {
			if current.State == StateStopped {
				return current, ErrStartFailed
			}
			if current.State != StateStartPending {
				return current, ErrTransition
			}
		} else if current.State != StateStopPending &&
			(!(current.State == StateRunning || current.State == StatePaused) || stoppedPID == 0 || current.PID != stoppedPID) {
			return current, ErrTransition
		}

		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-ticker.C:
			next, err := querySCMStatus(ctx, query)
			if err != nil {
				return current, err
			}
			current = next
		}
	}
}

func (c Controller) connect(ctx context.Context) (windows.Handle, error) {
	if len(c.name) == 0 {
		return 0, ErrInvalidName
	}
	if ctx == nil {
		return 0, errors.New("Windows service operation requires a context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	return manager, classifySCMError("connect to local SCM", err)
}

func (c Controller) open(ctx context.Context, manager windows.Handle, rights uint32) (windows.Handle, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if c.executable != "" {
		rights |= windows.SERVICE_QUERY_CONFIG
	}
	service, err := windows.OpenService(manager, &c.name[0], rights)
	if err != nil {
		return 0, false, classifySCMError("open SCM service", err)
	}
	if c.executable != "" {
		automatic, err := c.verifyInstalled(service)
		if err != nil {
			closeSCMHandle(service, &err)
			return 0, false, err
		}
		return service, automatic, nil
	}
	return service, false, nil
}

func (c Controller) verifyInstalled(handle windows.Handle) (bool, error) {
	if _, err := checkOperator(); err != nil {
		return false, err
	}
	service := mgr.Service{Handle: handle}
	config, err := service.Config()
	if err != nil {
		return false, classifySCMError("query SCM service configuration", err)
	}
	if err := msi.VerifyMachineService(config, c.executable); err != nil {
		return false, errors.Join(msi.ErrMachineOwnerMismatch, err)
	}
	return config.StartType == mgr.StartAutomatic, nil
}

func querySCMStatus(ctx context.Context, handle windows.Handle) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	var native windows.SERVICE_STATUS_PROCESS
	var needed uint32
	if err := windows.QueryServiceStatusEx(handle, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&native)), uint32(unsafe.Sizeof(native)), &needed); err != nil {
		return Status{}, classifySCMError("query SCM service status", err)
	}
	status := Status{
		State:                   State(native.CurrentState),
		Win32ExitCode:           native.Win32ExitCode,
		ServiceSpecificExitCode: native.ServiceSpecificExitCode,
	}
	switch status.State {
	case StateRunning, StatePaused, StateContinuePending, StatePausePending:
		status.PID = native.ProcessId
	case StateStopped, StateStartPending, StateStopPending:
	default:
		return status, fmt.Errorf("unrecognized state from SCM: %d", native.CurrentState)
	}
	return status, ctx.Err()
}

func classifySCMError(operation string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		err = errors.Join(ErrAccessDenied, err)
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		err = errors.Join(ErrNotFound, err)
	case errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE):
		err = errors.Join(ErrTransition, err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func closeSCMHandle(handle windows.Handle, result *error) {
	if err := windows.CloseServiceHandle(handle); err != nil {
		*result = errors.Join(*result, fmt.Errorf("close SCM handle: %w", err))
	}
}
