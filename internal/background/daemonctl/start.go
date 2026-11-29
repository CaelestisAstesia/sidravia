// Package daemonctl owns discovery and lifecycle coordination for the
// local sidraviad process. CLI presentation deliberately remains outside it.
package daemonctl

import (
	"context"
	"fmt"
	"os"
	"time"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
)

const (
	ensureTotalWait    = 5 * time.Second
	ensurePollInterval = 200 * time.Millisecond
)

type daemonLaunch struct {
	exited  <-chan error
	pid     int
	alive   func() (bool, error)
	release func()
}

type safeOperationError struct {
	label string
	cause error
}

func (e *safeOperationError) Error() string { return e.label + "失败" }
func (e *safeOperationError) Unwrap() error { return e.cause }
func wrapSafeOperation(label string, cause error) error {
	if cause == nil {
		return nil
	}
	return &safeOperationError{label: label, cause: cause}
}

type StartOutcome string

const (
	Started        StartOutcome = "started"
	AlreadyRunning StartOutcome = "already_running"
)

type dependencies struct {
	runtimeInfoPath func(productlayout.Namespace) (string, error)
	readRuntimeInfo func(string) (contract.RuntimeInfo, error)
	connect         func(context.Context, contract.RuntimeInfo, Identity) (Client, error)
	launch          func(launchcontract.Options, string) (daemonLaunch, error)
	namespace       func() (productlayout.Namespace, error)
	callTimeout     time.Duration
	totalWait       time.Duration
	pollInterval    time.Duration
}

func defaultDependencies() dependencies {
	return dependencies{
		runtimeInfoPath: func(ns productlayout.Namespace) (string, error) {
			layout, err := productlayout.ResolveNamespace(ns)
			if err != nil {
				return "", err
			}
			return layout.RuntimeInfoPath, nil
		},
		readRuntimeInfo: ReadRuntimeInfo,
		connect: func(ctx context.Context, info contract.RuntimeInfo, identity Identity) (Client, error) {
			return client.Connect(ctx, info.Endpoint, info.Token, identity.BuildID)
		},
		launch: launchDaemonProcess,
		namespace: func() (productlayout.Namespace, error) {
			return productlayout.NewNamespace(os.Getenv(launchcontract.EnvNamespace))
		},
		callTimeout:  2 * time.Second,
		totalWait:    ensureTotalWait,
		pollInterval: ensurePollInterval,
	}
}

// EnsureHeadless performs one hot probe, then at most one cold or stale
// headless launch and fixed readiness polling. It does not remove runtime info.
func EnsureHeadless(identity Identity, logLevel string) (StartOutcome, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return "", wrapSafeOperation("运行命名空间", err)
	}
	options := headlessOptions(ns)
	return ensureWithNamespace(identity, options, logLevel, ns, deps)
}

func headlessOptionsWithNamespace(deps dependencies) (launchcontract.Options, error) {
	ns, err := deps.namespace()
	if err != nil {
		return launchcontract.Options{}, wrapSafeOperation("运行命名空间", err)
	}
	return headlessOptions(ns), nil
}

func headlessOptions(ns productlayout.Namespace) launchcontract.Options {
	return launchcontract.Options{Mode: launchcontract.ModeHeadless, Namespace: ns.String()}
}

func ensure(identity Identity, options launchcontract.Options, logLevel string, deps dependencies) (StartOutcome, error) {
	ns, err := deps.namespace()
	if err != nil {
		return "", wrapSafeOperation("运行命名空间", err)
	}
	return ensureWithNamespace(identity, options, logLevel, ns, deps)
}

func ensureWithNamespace(identity Identity, options launchcontract.Options, logLevel string, ns productlayout.Namespace, deps dependencies) (StartOutcome, error) {
	return ensureInContext(context.Background(), identity, options, logLevel, ns, deps)
}

func ensureInContext(ctx context.Context, identity Identity, options launchcontract.Options, logLevel string, ns productlayout.Namespace, deps dependencies) (StartOutcome, error) {
	if err := options.Validate(); err != nil {
		return "", err
	}
	result, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return "", err
	}
	if result.State == ProbeReachable {
		if !matchesOptions(result.Status, options) {
			return "", ErrModeConflict
		}
		return AlreadyRunning, nil
	}
	if result.State == ProbeIncompatible {
		return "", ErrIncompatibleGeneration
	}
	if result.State == ProbeUnreachable && result.Status != nil {
		if result.Status.ProductVersion != identity.ProductVersion || result.Status.BuildID != identity.BuildID {
			return "", ErrIncompatibleGeneration
		}
		return "", ErrModeConflict
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	launched, err := deps.launch(options, logLevel)
	if err != nil {
		return "", wrapSafeOperation("启动 sidraviad", err)
	}
	// A GUI restart can see the old IPC endpoint disappear before its host
	// releases the singleton. Only that policy may relaunch an observed
	// contended child, at most twice inside the original readiness deadline.
	var relaunch func() (daemonLaunch, error)
	if options.Mode == launchcontract.ModeDesktop && options.SkipAutoLogin {
		relaunch = func() (daemonLaunch, error) { return deps.launch(options, logLevel) }
	}
	if err := waitForReadinessInContext(ctx, deps.totalWait, deps.pollInterval, launched.exited, func() (bool, error) {
		result, err := probeInContext(ctx, identity, ns, deps)
		if err != nil {
			return false, err
		}
		if result.State == ProbeIncompatible {
			return false, ErrIncompatibleGeneration
		}
		if result.State == ProbeReachable && !matchesOptions(result.Status, options) {
			return false, ErrModeConflict
		}
		return result.State == ProbeReachable && matchesOptions(result.Status, options), nil
	}, relaunch); err != nil {
		return "", err
	}
	return Started, nil
}

// AcquireHeadless ensures a matching headless daemon and opens one direct IPC client.
// Cancellation stops discovery/readiness waiting; it does not stop a launched daemon.
func AcquireHeadless(ctx context.Context, identity Identity, logLevel string) (Client, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return nil, wrapSafeOperation("运行命名空间", err)
	}
	if layout, registered, err := serviceLayout(ns); registered || err != nil {
		if err != nil {
			return nil, err
		}
		return connectService(ctx, identity, layout)
	}
	options := headlessOptions(ns)
	return acquireWithNamespace(ctx, identity, options, logLevel, ns, deps)
}

func acquire(ctx context.Context, identity Identity, options launchcontract.Options, logLevel string, deps dependencies) (Client, error) {
	ns, err := deps.namespace()
	if err != nil {
		return nil, wrapSafeOperation("运行命名空间", err)
	}
	return acquireWithNamespace(ctx, identity, options, logLevel, ns, deps)
}

func acquireWithNamespace(ctx context.Context, identity Identity, options launchcontract.Options, logLevel string, ns productlayout.Namespace, deps dependencies) (Client, error) {
	if _, err := ensureInContext(ctx, identity, options, logLevel, ns, deps); err != nil {
		return nil, err
	}
	result, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return nil, err
	}
	if result.State != ProbeReachable || !matchesOptions(result.Status, options) {
		return nil, fmt.Errorf("无法连接 daemon（未找到运行中的 daemon）")
	}
	connectCtx, cancel := context.WithTimeout(ctx, deps.callTimeout)
	defer cancel()
	return deps.connect(connectCtx, result.Info, identity)
}
