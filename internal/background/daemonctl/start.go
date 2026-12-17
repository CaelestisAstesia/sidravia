// Package daemonctl owns discovery and lifecycle coordination for the
// local sidraviad process. CLI presentation deliberately remains outside it.
package daemonctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"sidravia/internal/background/instancelock"
	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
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
	verifyInstallation func(int) error
	singletonBusy      func(productlayout.Namespace, string) (bool, error)
	runtimeInfoPath    func(productlayout.Namespace) (string, error)
	readRuntimeInfo    func(string) (contract.RuntimeInfo, error)
	connect            func(context.Context, contract.RuntimeInfo, Identity) (Client, error)
	launch             func(launchcontract.Options, string) (daemonLaunch, error)
	namespace          func() (productlayout.Namespace, error)
	callTimeout        time.Duration
	totalWait          time.Duration
	pollInterval       time.Duration
}

func defaultDependencies() dependencies {
	return dependencies{
		verifyInstallation: verifyApplicationInstallation,
		singletonBusy:      instancelock.Busy,
		runtimeInfoPath:    applicationRuntimePath,
		readRuntimeInfo:    ReadRuntimeInfo,
		connect:            connectIPC,
		launch:             launchDaemonProcess,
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
	return EnsureHeadlessMode(identity, logLevel, "")
}

func EnsureHeadlessMode(identity Identity, logLevel string, mode contract.SessionMode) (StartOutcome, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return "", wrapSafeOperation("运行命名空间", err)
	}
	options := headlessOptions(ns)
	options.SessionMode = mode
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
	readinessWait := deps.totalWait
	if result.leaseBusy {
		// A stopped IPC endpoint can precede release of the daemon's lease.
		// Explicit startup waits for that lease or for a reachable winner.
		deadline := time.Now().Add(readinessWait)
		err := waitForReadinessInContext(ctx, readinessWait, deps.pollInterval, nil, func() (bool, error) {
			current, err := probeInContext(ctx, identity, ns, deps)
			result = current
			return !current.leaseBusy, err
		}, nil)
		if err != nil {
			return "", err
		}
		readinessWait = time.Until(deadline)
	}
	if result.State == ProbeReachable {
		if !matchesOptions(result.Status, options) {
			return "", ErrModeConflict
		}
		if err := deps.verifyInstallation(result.Info.PID); err != nil {
			return "", err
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
	if (options.Mode == launchcontract.ModeDesktop || options.SessionMode == contract.SessionMulti) && result.State != ProbeStopped {
		return "", ErrConnectionUnavailable
	}
	if readinessWait <= 0 {
		return "", &daemonReadinessTimeoutError{}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	stale := result.State == ProbeStopped && result.Info.PID != 0 && !matchesIdentity(identity, result.Info)
	previous := result.Info
	launched, err := deps.launch(options, logLevel)
	if err != nil {
		return "", wrapSafeOperation("启动 sidraviad", err)
	}
	// A contender, a stopping generation, or a brief lease observation
	// can race the first child. Retry only when discovery confirms absence.
	relaunch := func() (daemonLaunch, error) {
		current, err := probeInContext(ctx, identity, ns, deps)
		if err != nil || current.State != ProbeStopped {
			return daemonLaunch{}, err
		}
		return deps.launch(options, logLevel)
	}
	if err := waitForReadinessInContext(ctx, readinessWait, deps.pollInterval, launched.exited, func() (bool, error) {
		result, err := probeInContext(ctx, identity, ns, deps)
		if err != nil {
			return false, err
		}
		if result.State == ProbeIncompatible {
			// Our child takes the lease before it replaces the stale record.
			// Wait only for that exact record, within the original deadline.
			if stale && previous == result.Info {
				return false, nil
			}
			return false, ErrIncompatibleGeneration
		}
		if result.State == ProbeReachable && !matchesOptions(result.Status, options) {
			return false, ErrModeConflict
		}
		if result.State != ProbeReachable {
			return false, nil
		}
		if err := deps.verifyInstallation(result.Info.PID); err != nil {
			return false, err
		}
		return true, nil
	}, relaunch); err != nil {
		return "", err
	}
	return Started, nil
}

// AcquireForOperation connects business commands to the selected backend, launching headless when needed.
// Cancellation stops discovery/readiness waiting; it does not stop a launched daemon.
func AcquireForOperation(ctx context.Context, identity Identity) (Client, error) {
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
	conn, err := acquireWithNamespace(ctx, identity, options, "", ns, deps)
	if errors.Is(err, errMachineService) {
		machine, _, err := openMachine(ctx, identity)
		return machine.Client, err
	}
	return conn, err
}

func acquire(ctx context.Context, identity Identity, options launchcontract.Options, logLevel string, deps dependencies) (Client, error) {
	ns, err := deps.namespace()
	if err != nil {
		return nil, wrapSafeOperation("运行命名空间", err)
	}
	return acquireWithNamespace(ctx, identity, options, logLevel, ns, deps)
}

func acquireWithNamespace(ctx context.Context, identity Identity, options launchcontract.Options, logLevel string, ns productlayout.Namespace, deps dependencies) (Client, error) {
	if _, err := ensureInContext(ctx, identity, options, logLevel, ns, deps); err != nil && !errors.Is(err, ErrModeConflict) {
		return nil, err
	}
	result, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return nil, err
	}
	if result.State == ProbeIncompatible {
		return nil, ErrIncompatibleGeneration
	}
	if result.State != ProbeReachable {
		return nil, fmt.Errorf("无法连接 daemon（未找到运行中的 daemon）")
	}
	if !matchesOptions(result.Status, options) && !(options.Mode == launchcontract.ModeHeadless && (result.Status.Mode == string(launchcontract.ModeDesktop) || result.Status.Mode == string(launchcontract.ModeHeadless) && result.Status.SessionMode == contract.SessionMulti)) {
		return nil, ErrModeConflict
	}
	if err := deps.verifyInstallation(result.Info.PID); err != nil {
		return nil, err
	}
	connectCtx, cancel := context.WithTimeout(ctx, deps.callTimeout)
	defer cancel()
	return deps.connect(connectCtx, result.Info, identity)
}

// AdvancedConnections selects one verified headless generation for the whole batch.
// A down operation only observes a stopped namespace; it must never launch it.
func AdvancedConnections(ctx context.Context, identity Identity, start bool) (func(context.Context) (Client, error), error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return nil, err
	}
	if _, registered, err := serviceLayout(ns); err != nil {
		return nil, err
	} else if registered {
		return nil, ErrModeConflict
	}
	options := headlessOptions(ns)
	options.SessionMode = contract.SessionMulti
	if start {
		if _, err := ensureInContext(ctx, identity, options, "", ns, deps); err != nil {
			return nil, err
		}
	}
	result, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return nil, err
	}
	switch result.State {
	case ProbeStopped:
		return nil, ErrDaemonStopped
	case ProbeIncompatible:
		return nil, ErrIncompatibleGeneration
	case ProbeReachable:
	default:
		return nil, ErrConnectionUnavailable
	}
	if !matchesOptions(result.Status, options) {
		return nil, ErrModeConflict
	}
	if err := deps.verifyInstallation(result.Info.PID); err != nil {
		return nil, err
	}
	return func(member context.Context) (Client, error) {
		dial, cancel := context.WithTimeout(member, deps.callTimeout)
		defer cancel()
		return deps.connect(dial, result.Info, identity)
	}, nil
}
