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
	Info              contract.RuntimeInfo
	Status            contract.StatusResult
	serviceGeneration string
}

// OpenGUI opens the user's backend. A compatible headless process retains
// its independent lifetime; only a desktop launch receives the GUI owner.
func OpenGUI(identity Identity, ownerPID int, level string, skipAutoLogin bool) (DesktopBootstrapResult, error) {
	result, err := bootstrapForOwner(identity, ownerPID, level, skipAutoLogin, defaultDependencies())
	if errors.Is(err, ErrModeConflict) {
		return ConnectHeadlessForGUI(identity, ownerPID)
	}
	return result, err
}

// ConnectHeadlessForGUI only inspects the current generation. Reconnecting
// after an explicit daemon stop must not start a replacement.
func ConnectHeadlessForGUI(identity Identity, _ int) (DesktopBootstrapResult, error) {
	result, err := Probe(identity)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	switch result.State {
	case ProbeStopped:
		return DesktopBootstrapResult{}, ErrDaemonStopped
	case ProbeIncompatible:
		return DesktopBootstrapResult{}, ErrIncompatibleGeneration
	case ProbeReachable:
		if !MatchesMode(result.Status, launchcontract.ModeHeadless, 0) {
			return DesktopBootstrapResult{}, ErrModeConflict
		}
		if err := verifyDesktopInstallation(result.Info.PID); err != nil {
			return DesktopBootstrapResult{}, err
		}
		return DesktopBootstrapResult{Info: result.Info, Status: *result.Status}, nil
	default:
		return DesktopBootstrapResult{}, ErrConnectionUnavailable
	}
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
	return bootstrapForOwner(identity, ownerPID, level, skipAutoLogin, defaultDependencies())
}

func bootstrapForOwner(identity Identity, ownerPID int, level string, skipAutoLogin bool, deps dependencies) (DesktopBootstrapResult, error) {
	if level != "" && level != "info" && level != "debug" && level != "trace" {
		return DesktopBootstrapResult{}, launchcontract.ErrInvalidOptions
	}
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

// OpenGUIForMSIRecovery starts an owned desktop generation with the one-use
// installer permission. It must not attach to a different user's generation.
func OpenGUIForMSIRecovery(identity Identity, ownerPID int, level, operation string) (DesktopBootstrapResult, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	options, err := desktopOptionsFromCaller(ownerPID, ns)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	options.SkipAutoLogin = true
	options.LogLevel = level
	options.MSIRecoveryOperation = operation
	if operation == "" || options.Validate() != nil {
		return DesktopBootstrapResult{}, launchcontract.ErrInvalidOptions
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

// ObserveGUI confirms an existing backend without creating a new generation.
func ObserveGUI(id Identity, owner int, generation string) (DesktopBootstrapResult, error) {
	result, err := observeGUIOnce(id, owner, generation)
	if !errors.Is(err, ErrConnectionUnavailable) {
		return result, err
	}
	deps := defaultDependencies()
	err = waitForReadiness(deps.totalWait, deps.pollInterval, nil, func() (bool, error) {
		var probeErr error
		result, probeErr = observeGUIOnce(id, owner, generation)
		if errors.Is(probeErr, ErrConnectionUnavailable) {
			return false, nil
		}
		return probeErr == nil, probeErr
	})
	return result, err
}

func observeGUIOnce(id Identity, owner int, generation string) (DesktopBootstrapResult, error) {
	registered, err := HasService()
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	if registered {
		result, err := BootstrapManagedDesktop(id, owner)
		if err == nil && result.Status.SessionMode == contract.SessionMulti {
			return DesktopBootstrapResult{}, ErrMultiSession
		}
		return result, err
	}
	probe, err := Probe(id)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	switch probe.State {
	case ProbeStopped:
		return DesktopBootstrapResult{}, ErrDaemonStopped
	case ProbeIncompatible:
		return DesktopBootstrapResult{}, ErrIncompatibleGeneration
	case ProbeReachable:
		if probe.Status.Mode == contract.DaemonModeWindowsService {
			return DesktopBootstrapResult{Status: *probe.Status, serviceGeneration: probe.serviceGeneration}, nil
		}
		if err := verifyDesktopInstallation(probe.Info.PID); err != nil {
			return DesktopBootstrapResult{}, err
		}
		if probe.Status.SessionMode == contract.SessionMulti {
			return DesktopBootstrapResult{}, ErrMultiSession
		}
		if !MatchesMode(probe.Status, launchcontract.ModeHeadless, 0) && !MatchesDesktopOwner(probe.Status, owner, generation) {
			return DesktopBootstrapResult{}, ErrModeConflict
		}
		return DesktopBootstrapResult{Info: probe.Info, Status: *probe.Status}, nil
	default:
		return DesktopBootstrapResult{}, ErrConnectionUnavailable
	}
}
