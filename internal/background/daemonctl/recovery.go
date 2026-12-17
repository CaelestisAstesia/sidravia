package daemonctl

import (
	"context"

	"sidravia/internal/ipc/contract"
)

// StartHeadlessForRecovery returns only the exact new generation created by
// this launch. Singleton contention must never adopt a user's concurrent start.
func StartHeadlessForRecovery(identity Identity, logLevel string) (contract.RuntimeInfo, error) {
	if !desktopBootstrapSupported() {
		return contract.RuntimeInfo{}, ErrDesktopUnsupported
	}
	return startHeadlessForRecovery(identity, logLevel, defaultDependencies())
}
func startHeadlessForRecovery(identity Identity, level string, deps dependencies) (contract.RuntimeInfo, error) {
	return launchHeadlessRecovery(context.Background(), identity, level, "", "", deps)
}

func launchHeadlessRecovery(ctx context.Context, identity Identity, level string, mode contract.SessionMode, operation string, deps dependencies) (contract.RuntimeInfo, error) {
	ns, err := deps.namespace()
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	before, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	if before.State != ProbeStopped {
		return contract.RuntimeInfo{}, ErrModeConflict
	}
	options := headlessOptions(ns)
	options.SkipAutoLogin = true
	options.SessionMode = mode
	options.MSIRecoveryOperation = operation
	if err := options.Validate(); err != nil {
		return contract.RuntimeInfo{}, err
	}
	launched, err := deps.launch(options, level)
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	if launched.release != nil {
		defer launched.release()
	}
	if launched.pid <= 0 || launched.alive == nil {
		return contract.RuntimeInfo{}, ErrModeConflict
	}
	var ready contract.RuntimeInfo
	err = waitForReadiness(deps.totalWait, deps.pollInterval, launched.exited, func() (bool, error) {
		if err := confirmLaunchedProcess(launched); err != nil {
			return false, err
		}
		result, e := probeInContext(ctx, identity, ns, deps)
		if e != nil {
			return false, e
		}
		if result.State == ProbeReachable {
			if result.Info.PID != launched.pid || !matchesOptions(result.Status, options) {
				return false, ErrModeConflict
			}
			if err := confirmLaunchedProcess(launched); err != nil {
				return false, err
			}
			ready = result.Info
			return true, nil
		}
		if result.IncompatibleAfterLaunch(before) {
			return false, ErrIncompatibleGeneration
		}
		return false, nil
	})
	return ready, err
}

func confirmLaunchedProcess(process daemonLaunch) error {
	alive, err := process.alive()
	if err != nil {
		return wrapSafeOperation("观察 sidraviad 启动", err)
	}
	if !alive {
		return ErrModeConflict
	}
	return nil
}
