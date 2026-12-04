//go:build windows

package daemonctl

import (
	"context"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

// StartInstalledHeadlessForRecovery launches from a verified installation,
// which may differ from the detached MSI worker's own directory.
func StartInstalledHeadlessForRecovery(ctx context.Context, identity Identity, level string, mode contract.SessionMode, operation string, target productlayout.Layout) (contract.RuntimeInfo, error) {
	deps := defaultDependencies()
	deps.namespace = func() (productlayout.Namespace, error) { return target.Namespace, nil }
	deps.runtimeInfoPath = func(productlayout.Namespace) (string, error) { return target.RuntimeInfoPath, nil }
	launcher := defaultWindowsDaemonLauncherDeps()
	launcher.resolveLayout = func(productlayout.Namespace) (productlayout.Layout, error) { return target, nil }
	deps.launch = func(options launchcontract.Options, level string) (daemonLaunch, error) {
		return launchDaemonProcessWith(options, level, launcher)
	}
	return launchHeadlessRecovery(ctx, identity, level, mode, operation, deps)
}
