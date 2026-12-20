package serviceswitch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/winservice"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/msi"
	"sidravia/internal/installation/userservice"
)

func platformServiceOperation(ctx context.Context, identity daemonctl.Identity, action string, ns productlayout.Namespace) (userservice.ServiceState, error) {
	var state userservice.ServiceState
	if !ns.IsProduction() || (action != "status" && action != "start" && action != "stop") {
		return state, errors.ErrUnsupported
	}
	layout, facts, err := productlayout.ResolveInstallation()
	if err != nil {
		return state, err
	}
	if facts.DataMode != productlayout.ModeInstalled || facts.Package != "msi" || facts.CommandOwner != "system" {
		return state, errors.ErrUnsupported
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		return state, err
	}
	directory := filepath.Join(root, "Sidravia")
	if !filepath.IsAbs(root) || !strings.EqualFold(layout.ExecutableDirectory, directory) {
		return state, userservice.ErrServiceConflict
	}
	// Layout also accepts a predecessor pending cleanup. SCM changes require
	// exactly one machine registration at the fixed installation destination.
	products, err := msi.PerMachine.Inventory(directory)
	if err != nil {
		return state, err
	}
	if len(products) != 1 {
		return state, userservice.ErrServiceConflict
	}
	if action == "status" {
		present, err := facts.UsesMachineService()
		if err != nil {
			return state, err
		}
		if !present {
			_, eligibleErr := winservice.EligibleOperatorSID()
			return userservice.ServiceState{Supported: eligibleErr == nil, RegistrationKnown: true, Directory: directory, OperatorAction: "install"}, nil
		}
	}
	controller, err := winservice.NewInstalledController(filepath.Join(directory, "sidraviad.exe"))
	if err != nil {
		return state, err
	}
	var status winservice.Status
	switch action {
	case "status":
		status, err = controller.Status(ctx)
		if errors.Is(err, winservice.ErrAccessDenied) && winservice.CanRequestGrant(ctx) {
			return userservice.ServiceState{
				Supported: true, RegistrationKnown: true, Directory: directory, OperatorAction: "grant",
			}, nil
		}
	case "start":
		status, _, err = controller.Start(ctx)
		if err == nil {
			err = daemonctl.ConfirmMachineService(ctx, identity, status.PID)
		}
	case "stop":
		var submitted bool
		status, submitted, err = controller.Stop(ctx)
		if err == nil && submitted && (status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0) {
			err = userservice.ErrServiceStop
		}
	}
	// A failed wait does not undo a submitted operation. Keep its error even
	// when a fresh observation shows the requested state.
	if err != nil && action != "status" {
		var observeErr error
		status, observeErr = controller.Status(ctx)
		if observeErr != nil {
			status = winservice.Status{}
			err = errors.Join(err, observeErr)
		}
	}
	return machineServiceResult(directory, action, status, err)
}

func machineServiceResult(directory, action string, status winservice.Status, err error) (userservice.ServiceState, error) {
	state, err := machineServiceState(directory, status, err)
	if action == "status" && err == nil && state.Registered && !state.Running {
		if state.Enabled {
			state.StartupAction = "manual"
		} else {
			state.StartupAction = "automatic"
			state.OperatorAction = "revoke"
		}
	}
	return state, err
}

func machineServiceState(directory string, status winservice.Status, err error) (userservice.ServiceState, error) {
	state := userservice.ServiceState{Supported: true}
	switch {
	case errors.Is(err, winservice.ErrAccessDenied):
		err = errors.Join(os.ErrPermission, err)
	case errors.Is(err, winservice.ErrNotFound):
		err = errors.Join(userservice.ErrServiceUnavailable, err)
	case errors.Is(err, msi.ErrMachineOwnerMismatch), errors.Is(err, winservice.ErrTransition):
		err = errors.Join(userservice.ErrServiceConflict, err)
	}
	if status.State != winservice.StateStopped && (status.State != winservice.StateRunning || status.PID == 0) {
		if err == nil {
			err = userservice.ErrServiceConflict
		}
		return state, err
	}
	state.Directory = directory
	state.RegistrationKnown = true
	state.Registered = true
	state.Enabled = status.Automatic
	state.Running = status.State == winservice.StateRunning
	if state.Running {
		state.MainPID = int(status.PID)
	}
	return state, err
}
