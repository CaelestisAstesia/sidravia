package msi

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

const machineService = "Sidravia"

// CheckMachineService is the read-only preflight for the trial MSI. The
// Installer owns the actual service transaction. A preflight does not lock
// out other administrators changing SCM configuration after the check.
func CheckMachineService(code, executable string, removing bool) error {
	return checkMachineService(code, executable, removing, false)
}

// CheckStoppedMachineService requires one registered product owning a stopped
// service. Operator authorization is separate from installation ownership.
func CheckStoppedMachineService(code, executable string) error {
	return checkMachineService(code, executable, true, true)
}

func checkMachineService(code, executable string, requireOwner, requireStopped bool) (result error) {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	member, err := windows.Token(0).IsMember(admins)
	if err != nil || !member || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.Join(errors.New("machine service check requires an elevated administrator"), err)
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		return err
	}
	directory := filepath.Join(root, "Sidravia")
	if !filepath.IsAbs(root) || !strings.EqualFold(executable, filepath.Join(directory, "sidraviad.exe")) {
		return errors.New("unexpected machine service destination")
	}
	products, err := PerMachine.Inventory(directory)
	if err != nil {
		return err
	}
	if requireOwner {
		product, found := products[code]
		if !found || len(products) != 1 {
			return errors.New("machine service has no unique owning product")
		}
		if _, err := PerMachine.HasDesktop(product); err != nil {
			return err
		}
	} else if len(products) != 0 {
		return errors.New("machine product already installed")
	}

	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, windows.CloseServiceHandle(scm)) }()
	access := uint32(windows.SERVICE_QUERY_CONFIG)
	if requireStopped {
		access |= windows.SERVICE_QUERY_STATUS
	}
	handle, err := windows.OpenService(scm, msiString(machineService), access)
	if !requireOwner && errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	service := mgr.Service{Handle: handle}
	defer func() { result = errors.Join(result, service.Close()) }()
	if !requireOwner {
		return errors.New("machine service name already in use")
	}
	config, err := service.Config()
	if err != nil {
		return err
	}
	if err := verifyMachineService(config, executable); err != nil {
		return err
	}
	if requireStopped {
		status, err := service.Query()
		if err != nil || status.State != windows.SERVICE_STOPPED || status.ProcessId != 0 {
			return errors.Join(errors.New("machine service is not stopped"), err)
		}
	}
	return nil
}

func verifyMachineService(config mgr.Config, executable string) error {
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 3 || !strings.EqualFold(args[0], executable) ||
		args[1] != "--windows-service" || args[2] != machineService ||
		config.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS || config.StartType != mgr.StartManual ||
		config.ErrorControl != mgr.ErrorNormal || len(config.Dependencies) != 0 ||
		!strings.EqualFold(config.ServiceStartName, `NT SERVICE\Sidravia`) {
		return errors.Join(errors.New("machine service configuration does not match installed product"), err)
	}
	return nil
}
