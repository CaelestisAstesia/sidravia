package serviceswitch

import (
	"context"
	"os"
	"sidravia/internal/background/daemonctl"
	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice"
)

// ServiceOperation executes an explicit user action, using the same registration
// that bootstrap reads and the caller's expected IPC generation for readiness.
func ServiceOperation(ctx context.Context, identity daemonctl.Identity, action string) (userservice.ServiceState, error) {
	ns, err := productlayout.NewNamespace(os.Getenv(launchcontract.EnvNamespace))
	if err != nil {
		return userservice.ServiceState{}, err
	}
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return userservice.ServiceState{}, err
	}
	if action == "replace" {
		return replaceService(ctx, identity, layout)
	}
	return userservice.Service(ctx, action, layout, func(ctx context.Context, target productlayout.Layout) error {
		return daemonctl.WaitForService(ctx, identity, target)
	})
}

// RestartService applies an explicit level and returns the confirmed daemon
// generation for callers that need to reconnect.
func RestartService(ctx context.Context, identity daemonctl.Identity, level string) (userservice.ServiceState, daemonctl.DesktopBootstrapResult, error) {
	var confirmed daemonctl.DesktopBootstrapResult
	ns, err := productlayout.NewNamespace(os.Getenv(launchcontract.EnvNamespace))
	if err != nil {
		return userservice.ServiceState{}, confirmed, err
	}
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return userservice.ServiceState{}, confirmed, err
	}
	state, err := userservice.RestartWithLogLevel(ctx, layout, level, func(ctx context.Context, target productlayout.Layout) (int, string, error) {
		probe, err := daemonctl.WaitForRegisteredService(ctx, identity, target)
		if err != nil {
			return 0, "", err
		}
		confirmed = daemonctl.DesktopBootstrapResult{Info: probe.Info, Status: *probe.Status}
		return probe.Info.PID, probe.Status.LogLevel, nil
	})
	if err != nil {
		return state, daemonctl.DesktopBootstrapResult{}, err
	}
	return state, confirmed, nil
}
