package msi

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

const machineService = "Sidravia"

var (
	ErrMachineRegistrationPresent = errors.New("machine service registration must be absent before installation, removal or replacement")
	ErrMachineOwnerMismatch       = errors.New("machine service ownership does not match the installed products")
	ErrMachineServiceActive       = errors.New("machine service is not stopped")
)

func requireRegistrationAbsent(root registry.Key, path string) error {
	key, err := registry.OpenKey(root, path, registry.READ|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(ErrMachineRegistrationPresent, key.Close())
}

// MachineServiceInstalled treats only confirmed absence as application mode.
// An inaccessible service must never cause a second daemon to be launched.
func MachineServiceInstalled() (present bool, result error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, err
	}
	defer func() { result = errors.Join(result, windows.CloseServiceHandle(scm)) }()
	h, err := windows.OpenService(scm, msiString(machineService), windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, requireRegistrationAbsent(registry.LOCAL_MACHINE, `SOFTWARE\Sidravia\Service`)
	}
	if err != nil {
		return false, err
	}
	return true, windows.CloseServiceHandle(h)
}

// CheckStoppedMachineService requires one registered product owning a stopped
// service. Operator authorization is separate from installation ownership.
func CheckStoppedMachineService(code, executable string) error {
	if err := checkServiceTarget(executable, requireManual, code); err != nil {
		return err
	}
	present, err := MachineServiceInstalled()
	if err == nil && !present {
		return windows.ERROR_SERVICE_DOES_NOT_EXIST
	}
	return err
}

// A grant must not create, and a revocation must not leave, an
// automatically starting service without a designated operator.
func requireManual(automatic bool) error {
	if automatic {
		return ErrMachineOwnerMismatch
	}
	return nil
}

func checkServiceTarget(executable string, checkStartup func(bool) error, code string) error {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	member, err := windows.Token(0).IsMember(admins)
	if err != nil || !member || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.Join(errors.New("machine service check requires an elevated administrator"), err)
	}
	return inspectMachineService(executable, checkStartup, func(products map[string]Product) error {
		product, found := products[code]
		if len(products) != 1 || !found || !machineProduct(product) {
			return ErrMachineOwnerMismatch
		}
		_, err := PerMachine.HasDesktop(product)
		return err
	})
}

// The Installer owns the transaction. This read-only check does not lock
// out other administrators changing SCM configuration after the check.
func inspectMachineService(executable string, checkStartup func(bool) error, checkOwners func(map[string]Product) error) (result error) {
	directory, err := machineDirectory()
	if err != nil {
		return err
	}
	if !strings.EqualFold(executable, filepath.Join(directory, "sidraviad.exe")) {
		return errors.New("unexpected machine service destination")
	}
	products, err := PerMachine.Inventory(directory)
	if err != nil {
		return err
	}
	if err := checkOwners(products); err != nil {
		return err
	}
	requireOwner := len(products) != 0
	if !requireOwner {
		// Inventory has no installed machine client on a first install, so its
		// opposite-scope conflict check does not run. Check it explicitly.
		users, err := PerUser.Inventory(directory)
		if err != nil || len(users) != 0 {
			return errors.Join(ErrMachineOwnerMismatch, err)
		}
	}

	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, windows.CloseServiceHandle(scm)) }()
	access := uint32(windows.SERVICE_QUERY_CONFIG)
	if requireOwner {
		access |= windows.SERVICE_QUERY_STATUS
	}
	handle, err := windows.OpenService(scm, msiString(machineService), access)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return requireRegistrationAbsent(registry.LOCAL_MACHINE, `SOFTWARE\Sidravia\Service`)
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
	if err := VerifyMachineService(config, executable); err != nil {
		return err
	}

	if err := checkStartup(config.StartType == mgr.StartAutomatic); err != nil {
		return err
	}
	status, err := service.Query()
	if err != nil {
		return err
	}
	if status.State != windows.SERVICE_STOPPED {
		return ErrMachineServiceActive
	}
	return nil
}

// VerifyMachineService matches an SCM configuration to an already verified
// machine installation. It does not check MSI registration or caller rights.
func VerifyMachineService(config mgr.Config, executable string) error {
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 3 || !strings.EqualFold(args[0], executable) ||
		args[1] != "--windows-service" || args[2] != machineService ||
		config.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS || (config.StartType != mgr.StartManual && config.StartType != mgr.StartAutomatic) ||
		config.ErrorControl != mgr.ErrorNormal || len(config.Dependencies) != 0 ||
		!strings.EqualFold(config.ServiceStartName, `NT SERVICE\Sidravia`) {
		return errors.Join(errors.New("machine service configuration does not match installed product"), err)
	}
	return nil
}

func machineDirectory() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil || !filepath.IsAbs(root) {
		return "", errors.Join(ErrMachineOwnerMismatch, err)
	}
	return filepath.Join(root, "Sidravia"), nil
}

// InstalledServiceTarget identifies the installation for an operator preview.
// Only the installed manager can request it, never an extracted MSI action.
func InstalledServiceTarget() (Product, string, error) {
	return installedTarget(requireManual)
}

// InstalledStartupTarget also accepts an already provisioned automatic service.
// The caller must check the registered operator before offering a change.
func InstalledStartupTarget() (Product, string, bool, error) {
	if present, err := MachineServiceInstalled(); err != nil || !present {
		return Product{}, "", false, errors.Join(ErrMachineOwnerMismatch, err)
	}
	var automatic bool
	product, exe, err := installedTarget(func(value bool) error { automatic = value; return nil })
	return product, exe, automatic, err
}

func installedTarget(checkStartup func(bool) error) (Product, string, error) {
	directory, err := machineDirectory()
	if err != nil {
		return Product{}, "", err
	}
	manager, err := os.Executable()
	if err != nil || !strings.EqualFold(manager, filepath.Join(directory, "sidraviamanager.exe")) {
		return Product{}, "", errors.Join(ErrMachineOwnerMismatch, err)
	}
	executable := filepath.Join(directory, "sidraviad.exe")
	for _, path := range []string{directory, manager, executable} {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return Product{}, "", err
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != (path == directory) {
			return Product{}, "", errors.Join(ErrMachineOwnerMismatch, err)
		}
	}
	products, err := PerMachine.Inventory(directory)
	if err != nil || len(products) != 1 {
		return Product{}, "", errors.Join(ErrMachineOwnerMismatch, err)
	}
	for _, product := range products {
		if !machineProduct(product) {
			return Product{}, "", ErrMachineOwnerMismatch
		}
		if err := checkServiceTarget(executable, checkStartup, product.Code); err != nil {
			return Product{}, "", err
		}
		return product, executable, nil
	}
	return Product{}, "", ErrMachineOwnerMismatch
}
