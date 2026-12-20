package daemonctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice/registration"
)

var errMachineService = errors.New("Windows 系统服务不使用应用后台记录")

// Only a registered Windows service supersedes the application runtime.
func applicationRuntimePath(ns productlayout.Namespace) (string, error) {
	if !ns.IsProduction() {
		layout, err := productlayout.ResolveNamespace(ns)
		return layout.RuntimeInfoPath, err
	}
	layout, facts, err := productlayout.ResolveInstallation()
	if err != nil {
		return "", err
	}
	service, err := facts.UsesMachineService()
	if err != nil {
		return "", err
	}
	return installedRuntimePath(layout, facts, service)
}

func installedRuntimePath(layout productlayout.Layout, facts productlayout.Installation, service bool) (string, error) {
	if facts.Package == "msi" && !facts.IsPerUserMSI() {
		if facts.DataMode != productlayout.ModeInstalled || facts.CommandOwner != "system" {
			return "", ErrInstallationMismatch
		}
		if service {
			return "", errMachineService
		}
	}
	return layout.RuntimeInfoPath, nil
}

func serviceLayout(ns productlayout.Namespace) (productlayout.Layout, bool, error) {
	if !ns.IsProduction() {
		return productlayout.Layout{}, false, nil
	}
	if productlayout.RunningInSidraviaFlatpak() {
		return productlayout.Layout{}, false, nil
	}
	layout, registered, err := registration.Lookup()
	if err != nil || !registered {
		return layout, registered, err
	}
	exe, err := os.Executable()
	if err != nil {
		return layout, false, err
	}
	if filepath.Dir(exe) != layout.ExecutableDirectory {
		return layout, false, ErrModeConflict
	}
	facts, err := productlayout.Inspect(layout.ExecutableDirectory)
	if err != nil {
		return layout, false, err
	}
	if facts.DataMode != layout.Mode {
		return layout, false, ErrModeConflict
	}
	return layout, true, nil
}

// ProbeRegisteredService observes the daemon for a specific systemd registration.
func ProbeRegisteredService(ctx context.Context, identity Identity, layout productlayout.Layout) (ProbeResult, error) {
	result, err := ProbeApplicationAt(ctx, identity, layout)
	if err != nil {
		return result, err
	}
	if result.State == ProbeReachable && result.Status.Mode != string(launchcontract.ModeSystemd) {
		return ProbeResult{}, ErrModeConflict
	}
	return result, nil
}

func connectService(ctx context.Context, identity Identity, layout productlayout.Layout) (Client, error) {
	conn, err := connectServiceGeneration(ctx, identity, layout)
	return conn.Client, err
}

func connectServiceGeneration(ctx context.Context, identity Identity, layout productlayout.Layout) (GenerationConnection, error) {
	result, err := ProbeRegisteredService(ctx, identity, layout)
	if err != nil {
		return GenerationConnection{}, err
	}
	if result.State == ProbeIncompatible {
		return GenerationConnection{}, ErrIncompatibleGeneration
	}
	if result.State != ProbeReachable {
		return GenerationConnection{}, ErrDaemonStopped
	}
	conn, err := Connect(ctx, identity, result.Info)
	if err != nil {
		return GenerationConnection{}, err
	}
	return connectionForGeneration(conn, result.Info), nil
}

// WaitForService confirms the registered unit's IPC, not merely systemd ActiveState.
func WaitForService(ctx context.Context, identity Identity, layout productlayout.Layout) error {
	_, err := WaitForRegisteredService(ctx, identity, layout)
	return err
}

// WaitForRegisteredService returns the IPC status that established readiness.
func WaitForRegisteredService(ctx context.Context, identity Identity, layout productlayout.Layout) (ProbeResult, error) {
	deps := defaultDependencies()
	ctx, cancel := context.WithTimeout(ctx, deps.totalWait)
	defer cancel()
	var result ProbeResult
	err := waitForReadinessInContext(ctx, deps.totalWait, deps.pollInterval, nil, func() (bool, error) {
		var err error
		result, err = ProbeRegisteredService(ctx, identity, layout)
		if err == nil && result.State == ProbeIncompatible {
			err = ErrIncompatibleGeneration
		}
		return result.State == ProbeReachable, err
	}, nil)
	return result, err
}

func bootstrapService(identity Identity, layout productlayout.Layout) (DesktopBootstrapResult, error) {
	result, err := ProbeRegisteredService(context.Background(), identity, layout)
	if err != nil {
		return DesktopBootstrapResult{}, err
	}
	switch result.State {
	case ProbeStopped:
		return DesktopBootstrapResult{}, ErrDaemonStopped
	case ProbeIncompatible:
		return DesktopBootstrapResult{}, ErrIncompatibleGeneration
	case ProbeReachable:
		return DesktopBootstrapResult{Info: result.Info, Status: *result.Status}, nil
	default:
		return DesktopBootstrapResult{}, ErrConnectionUnavailable
	}
}

func probeDefault(identity Identity) (ProbeResult, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return ProbeResult{}, err
	}
	layout, registered, err := serviceLayout(ns)
	if err != nil {
		return ProbeResult{}, err
	}
	if registered {
		return ProbeRegisteredService(context.Background(), identity, layout)
	}
	result, err := probeWithNamespace(identity, ns, deps)
	if errors.Is(err, errMachineService) {
		ctx, cancel := context.WithTimeout(context.Background(), deps.callTimeout)
		defer cancel()
		return probeMachineStatus(ctx, identity)
	}
	return result, err
}

// HasService reports a matching registration, without starting the daemon.
func HasService() (bool, error) {
	ns, err := defaultDependencies().namespace()
	if err != nil {
		return false, err
	}
	_, registered, err := serviceLayout(ns)
	return registered, err
}

func probeMachineStatus(ctx context.Context, identity Identity) (ProbeResult, error) {
	conn, result, err := openMachine(ctx, identity)
	if err != nil {
		return ProbeResult{}, err
	}
	if err := conn.Client.Close(); err != nil {
		return ProbeResult{}, wrapSafeOperation("关闭 Windows 系统服务连接", err)
	}
	return result, nil
}
