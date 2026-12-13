package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/logging"
	host "sidravia/internal/daemon/internal/endpoint"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
)

// Run checks installation admission before attempting the user instance lock.
// An acquired lock stays owned through runtime shutdown and log-sink close.
func Run(productVersion, buildID string) int {
	return runProcess(context.Background(), productVersion, buildID, nil, nil)
}

// RunWindowsService is called inside the SCM dispatcher's service callback.
func RunWindowsService(ctx context.Context, productVersion, buildID string, onReady func(), paths productlayout.Layout) int {
	for _, name := range []string{
		launchcontract.EnvMode, launchcontract.EnvSessionMode, launchcontract.EnvNamespace,
		launchcontract.EnvDesktopOwnerPID, launchcontract.EnvDesktopOwnerStart,
		launchcontract.EnvSystemdPackage, launchcontract.EnvSkipAutoLogin,
		launchcontract.EnvMSIRecoveryOperation,
	} {
		if os.Getenv(name) != "" {
			fmt.Fprintf(os.Stderr, "%s phase=parse_launch reason_code=%s\n", msgDaemonStartFailed, daemonFailureReason(launchcontract.ErrInvalidOptions))
			return 1
		}
	}
	return runProcess(ctx, productVersion, buildID, onReady, &paths)
}

func runProcess(ctx context.Context, productVersion, buildID string, onReady func(), service *productlayout.Layout) (code int) {
	acquire := startgate.AcquireDaemonRun
	if service != nil {
		// The service never consumes a user's MSI recovery permit.
		acquire = startgate.AcquireRun
	}
	releaseStart, startErr := acquire()
	if startErr != nil {
		if code := productlayout.Diagnostic(startErr); code != "" {
			fmt.Fprintf(os.Stderr, "无法确认程序布局（%s）。请检查安装是否完整。\n", code)
		} else if errors.Is(startErr, startgate.ErrSessionRecoverySuperseded) {
			fmt.Fprintln(os.Stderr, "更新会话恢复已失效，后台未启动。")
		} else {
			fmt.Fprintln(os.Stderr, "安装或更新正在进行，后台未启动。")
		}
		return 1
	}
	defer releaseStart()
	installation, err := productlayout.CurrentInstallation()
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法确认程序布局（%s）。请检查安装是否完整。\n", productlayout.ErrorCode(err))
		return 1
	}
	if service != nil {
		if installation.DataMode != productlayout.ModeInstalled || installation.Package != "msi" || installation.CommandOwner != "system" {
			fmt.Fprintln(os.Stderr, "Windows 服务需要系统级 MSI 安装。")
			return 1
		}
		// SCM owns the instance. Never open a managed user log in Session 0.
		return runMainWith(ctx, newDaemonLogger(os.Stderr, slog.LevelInfo), func(ctx context.Context, logger *slog.Logger) (runtimeLike, error) {
			rt, err := constructProductionSystem(ctx, logger, productVersion, buildID, service)
			if err != nil {
				return nil, err
			}
			rt.hostCfg.OnReady = onReady
			return rt, nil
		})
	}
	releaseInstance, err := acquireUserInstance()
	if errors.Is(err, host.ErrAlreadyRunning) {
		return launchcontract.ExitSingletonContention
	}
	if err != nil {
		phase := "acquire_instance"
		if errors.Is(err, launchcontract.ErrInvalidOptions) {
			phase = "parse_launch"
		}
		fmt.Fprintf(os.Stderr, "%s phase=%s reason_code=%s\n", msgDaemonStartFailed, phase, daemonFailureReason(err))
		return 1
	}
	defer func() {
		if err := releaseInstance(); err != nil {
			fmt.Fprintln(os.Stderr, "后台运行锁清理失败。")
			if code == 0 {
				code = 1
			}
		}
	}()
	logger, level, output, err := newProductionLogger()
	if err != nil {
		// Cannot log via slog yet; write the fixed safe line to stderr without
		// echoing the invalid value.
		fmt.Fprintf(os.Stderr, "%s phase=configure_logging reason_code=%s\n", msgDaemonStartFailed, daemonFailureReason(err))
		return 1
	}
	if traceLoggingEnabled(level) {
		logger.Warn(msgTraceLoggingSensitive, slog.String("event", eventTraceLoggingSensitive))
	}
	code = runMainWith(ctx, logger, func(ctx context.Context, logger *slog.Logger) (runtimeLike, error) {
		return constructProductionSystem(ctx, logger, productVersion, buildID, nil)
	})
	if output != nil {
		if err := output.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "诊断日志关闭失败")
		}
	}
	return code
}

// runtimeLike is the subset of *composedRuntime that the process boundary
// needs. It is a private seam so tests can inject a runtime that fails without
// constructing the full production object graph. It does not enlarge any public
// surface: runProcess calls runMainWith to construct the production runtime.
type runtimeLike interface {
	run(context.Context) error
}

// systemConstructor builds the production runtime. It is a private seam for the
// same reason as runtimeLike.
type systemConstructor func(context.Context, *slog.Logger) (runtimeLike, error)

// runMainWith is the process boundary shared by production and tests. Each
// failure path emits exactly one event and never includes the returned error or
// cause; logging does not replace error propagation, so the original error
// stays with the caller for ownership and tests.
func runMainWith(ctx context.Context, logger *slog.Logger, construct systemConstructor) int {
	rt, err := construct(ctx, logger)
	if err != nil {
		reportFatal(logger, eventDaemonStartFailed, msgDaemonStartFailed, "compose_runtime", err)
		return 1
	}
	if err := rt.run(ctx); err != nil {
		if errors.Is(err, host.ErrAlreadyRunning) {
			return launchcontract.ExitSingletonContention
		}
		reportFatal(logger, eventDaemonRuntimeFailed, msgDaemonRuntimeFailed, "run_runtime", err)
		return 1
	}
	return 0
}

// newProductionLogger constructs the single daemon-wide structured logger from
// SIDRAVIA_LOG_LEVEL. It returns the resolved level so callers can emit the
// Trace-sensitive startup warning. It must not mutate the package-global
// default logger.
func newProductionLogger() (*slog.Logger, slog.Level, io.Closer, error) {
	level, err := resolveLogLevel(os.Getenv("SIDRAVIA_LOG_LEVEL"))
	if err != nil {
		return nil, 0, nil, err
	}
	if os.Getenv(launchcontract.EnvManagedLog) != "1" {
		return newDaemonLogger(os.Stderr, level), level, nil, nil
	}
	ns, err := productlayout.NewNamespace(os.Getenv(launchcontract.EnvNamespace))
	if err != nil {
		return nil, 0, nil, err
	}
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return nil, 0, nil, err
	}
	output, err := logging.NewWriter(filepath.Dir(layout.DaemonLogPath), os.Stderr)
	if err != nil {
		return nil, 0, nil, err
	}
	return newDaemonLogger(output, level), level, output, nil
}

// newDaemonLogger builds a TextHandler logger at the given level over w. It is
// separated from newProductionLogger so tests can assert the handler shape and
// level without capturing process stderr.
func newDaemonLogger(w io.Writer, level slog.Level) *slog.Logger {
	return logging.NewTextLogger(w, level)
}

// reportFatal emits exactly one process-boundary failure event. It never
// includes the returned error or wrapped cause.
func reportFatal(logger *slog.Logger, event, msg, phase string, cause error) {
	var staged *runtimeFailure
	if errors.As(cause, &staged) {
		phase, cause = staged.phase, staged.cause
	}
	if endpointPhase := host.FailureStage(cause); endpointPhase != "" {
		phase = endpointPhase
	}
	logger.Error(msg, slog.String("event", event), slog.String("phase", phase), slog.String("reason_code", daemonFailureReason(cause)))
}

func daemonFailureReason(cause error) string {
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(cause, context.Canceled):
		return "canceled"
	case errors.Is(cause, os.ErrPermission):
		return "permission_denied"
	case errors.Is(cause, launchcontract.ErrInvalidOptions):
		return "invalid_launch_options"
	default:
		return "operation_failed"
	}
}

type runtimeFailure struct {
	phase string
	cause error
}

func (e *runtimeFailure) Error() string { return e.cause.Error() }
func (e *runtimeFailure) Unwrap() error { return e.cause }
