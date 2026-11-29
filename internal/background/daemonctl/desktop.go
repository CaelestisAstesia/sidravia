package daemonctl

import (
	"errors"
	"os"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

// DesktopBootstrapResult is authoritative only after desktop readiness has
// confirmed the exact requested owner and build identity.
type DesktopBootstrapResult struct {
	Info   contract.RuntimeInfo
	Status contract.StatusResult
}

func BootstrapDesktop(identity Identity, ownerPID int) (DesktopBootstrapResult, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return DesktopBootstrapResult{}, wrapSafeOperation("运行命名空间", err)
	}
	if layout, registered, err := serviceLayout(ns); registered || err != nil {
		if err != nil {
			return DesktopBootstrapResult{}, err
		}
		return bootstrapService(identity, layout)
	}

	return bootstrapDesktopWithNamespace(identity, ownerPID, ns, deps)
}

// BootstrapManagedDesktop is read-only, even if systemd registration has
// disappeared since the GUI observed it.
func BootstrapManagedDesktop(identity Identity, _ int) (DesktopBootstrapResult, error) {
	ns, err := defaultDependencies().namespace()
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	layout, registered, err := serviceLayout(ns)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	if !registered {
		return DesktopBootstrapResult{}, ErrDaemonStopped
	}
	return bootstrapService(identity, layout)
}

func bootstrapDesktopWithDependencies(identity Identity, ownerPID int, deps dependencies) (DesktopBootstrapResult, error) {
	ns, err := deps.namespace()
	if err != nil {
		return DesktopBootstrapResult{}, wrapSafeOperation("运行命名空间", err)
	}
	return bootstrapDesktopWithNamespace(identity, ownerPID, ns, deps)
}

func bootstrapDesktopWithNamespace(identity Identity, ownerPID int, ns productlayout.Namespace, deps dependencies) (DesktopBootstrapResult, error) {
	options, err := desktopOptionsFromCaller(ownerPID, ns)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	return bootstrapDesktop(identity, options, deps)
}

func desktopOptionsWithNamespace(ownerPID int, deps dependencies) (launchcontract.Options, error) {
	ns, err := deps.namespace()
	if err != nil {
		return launchcontract.Options{}, wrapSafeOperation("运行命名空间", err)
	}
	return desktopOptions(ownerPID, ns)
}

func desktopOptions(ownerPID int, ns productlayout.Namespace) (launchcontract.Options, error) {
	options, err := launchcontract.New(launchcontract.ModeDesktop, ownerPID, ns.String())
	if err != nil {
		return launchcontract.Options{}, err
	}
	return options, nil
}

// VerifyDesktopOwner checks the caller-supplied generation before desktop
// bootstrap or restart changes a daemon. The daemon independently pins it.
func VerifyDesktopOwner(pid int) (string, error) {
	if !desktopBootstrapSupported() {
		return "", ErrDesktopUnsupported
	}
	start := os.Getenv(launchcontract.EnvDesktopOwnerStart)
	options := launchcontract.Options{
		Mode: launchcontract.ModeDesktop, DesktopOwnerPID: pid, DesktopOwnerStart: start,
	}
	if start == "" || options.Validate() != nil {
		return "", ErrInvalidIdentity
	}
	alive, err := desktopOwnerRunning(pid, start)
	if err != nil || !alive {
		return "", errors.Join(ErrInvalidIdentity, err)
	}
	return start, nil
}

func desktopOptionsFromCaller(pid int, ns productlayout.Namespace) (launchcontract.Options, error) {
	options, err := desktopOptions(pid, ns)
	if err != nil {
		return launchcontract.Options{}, err
	}
	options.DesktopOwnerStart, err = VerifyDesktopOwner(pid)
	return options, err
}

func bootstrapDesktop(identity Identity, options launchcontract.Options, deps dependencies) (DesktopBootstrapResult, error) {
	ns, err := productlayout.NewNamespace(options.Namespace)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	if _, err := ensureWithNamespace(identity, options, options.LogLevel, ns, deps); err != nil {
		return DesktopBootstrapResult{}, err
	}
	result, err := probeWithNamespace(identity, ns, deps)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	if result.State != ProbeReachable || !matchesOptions(result.Status, options) ||
		result.Status.ProductVersion != identity.ProductVersion || result.Status.BuildID != identity.BuildID || result.Status.PID <= 0 {
		return DesktopBootstrapResult{}, ErrModeConflict
	}
	return DesktopBootstrapResult{Info: result.Info, Status: *result.Status}, nil
}

// BootstrapDesktopWithLogLevel starts a desktop generation with explicit launch policy.
// Hot generations are retained; the returned status owns the actual log level.
func BootstrapDesktopWithLogLevel(identity Identity, ownerPID int, level string, skipAutoLogin bool) (DesktopBootstrapResult, error) {
	if level != "info" && level != "debug" && level != "trace" {
		return DesktopBootstrapResult{}, launchcontract.ErrInvalidOptions
	}
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	if layout, registered, err := serviceLayout(ns); registered || err != nil {
		if err != nil {
			return DesktopBootstrapResult{}, err
		}
		return bootstrapService(identity, layout)
	}

	options, err := desktopOptionsFromCaller(ownerPID, ns)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	options.LogLevel = level
	options.SkipAutoLogin = skipAutoLogin
	if err := options.Validate(); err != nil {
		return DesktopBootstrapResult{}, err
	}
	return bootstrapDesktop(identity, options, deps)
}

// BootstrapDesktopForServiceSwitch starts a desktop generation for the exact
// owner observed by an in-progress registration switch.
func BootstrapDesktopForServiceSwitch(identity Identity, owner int, ns productlayout.Namespace, ownerStart, level string) (DesktopBootstrapResult, error) {
	options, err := desktopOptions(owner, ns)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	options.DesktopOwnerStart = ownerStart
	options.LogLevel = level
	return bootstrapDesktop(identity, options, defaultDependencies())
}
