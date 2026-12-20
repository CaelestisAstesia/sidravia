package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth"
	drcom520d "sidravia/internal/connection/auth/drcom520d/driver"
	drcom521d "sidravia/internal/connection/auth/drcom521d/driver"
	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/environment"
	app "sidravia/internal/daemon/internal/application"
	"sidravia/internal/daemon/internal/desktopowner"
	host "sidravia/internal/daemon/internal/endpoint"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/daemon/internal/supervisor"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/server"
)

// Operational event codes and fixed Simplified Chinese messages for the daemon
// process boundary. Messages are constant summaries; they are never constructed
// from an error, snapshot, request or response. Only the attributes listed in
// the stable schema ever appear on a record.
const (
	eventDaemonStartFailed      = "daemon_start_failed"
	eventDaemonRuntimeStarted   = "daemon_runtime_started"
	eventDaemonRuntimeFailed    = "daemon_runtime_failed"
	eventDaemonRuntimeStopped   = "daemon_runtime_stopped"
	eventNetworkSnapshotApplied = "network_snapshot_applied"
	eventDaemonStopRequested    = "daemon_stop_requested"
	eventAutomaticLoginFailed   = "automatic_login_failed"

	msgDaemonStartFailed      = "守护进程启动失败"
	msgDaemonRuntimeStarted   = "守护进程运行已启动"
	msgDaemonRuntimeFailed    = "守护进程运行失败"
	msgDaemonRuntimeStopped   = "守护进程运行已停止"
	msgNetworkSnapshotApplied = "网络快照已应用"
	msgDaemonStopRequested    = "守护进程停止请求已提交"
	msgAutomaticLoginFailed   = "自动登录失败"
)

type defaultPaths struct {
	profiles         string
	configurations   string
	runtimeInfo      string
	portable         bool
	credentialLayout *productlayout.Layout
}

type networkSnapshotSink interface {
	ApplySystemNetworkSnapshot(context.Context, environment.Snapshot) error
}

type startupActions interface {
	RecoverCredentials(context.Context) error
	PerformAutomaticLogin(context.Context, func(app.AutomaticLoginCredentialEvent)) error
}

type shutdownBoundary interface {
	Close() error
	Wait()
}

type ipcShutdownBoundary interface {
	Shutdown(context.Context) error
}

type composedRuntime struct {
	observer       environment.Observer
	snapshotSink   networkSnapshotSink
	startup        startupActions
	shutdown       shutdownBoundary
	ipcShutdown    ipcShutdownBoundary
	hostCfg        host.Config
	hostRunner     func(context.Context, host.Config) error
	logger         *slog.Logger
	productVersion string
	buildID        string
	launchOptions  launchcontract.Options
	desktopOwner   desktopowner.Watcher
	stopCh         chan struct{}
	networkTrace   *networkTraceRecorder
}

func deriveDefaultPaths(namespace string) (defaultPaths, error) {
	return deriveLaunchPaths(namespace, "")
}

func deriveLaunchPaths(namespace, packageMode string) (defaultPaths, error) {
	ns, err := productlayout.NewNamespace(namespace)
	if err != nil {
		return defaultPaths{}, fmt.Errorf("sidraviad: invalid runtime namespace: %w", err)
	}
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return defaultPaths{}, fmt.Errorf("sidraviad: derive default paths: %w", err)
	}
	if packageMode != "" && (string(layout.Mode) != packageMode ||
		(layout.Mode == productlayout.ModeInstalled && !productlayout.SystemManaged(layout))) {
		return defaultPaths{}, errors.New("sidraviad: registered package layout changed")
	}
	return defaultPaths{
		profiles:         layout.InstitutionProfilesDirectory,
		configurations:   layout.ConfigurationsPath,
		runtimeInfo:      layout.RuntimeInfoPath,
		portable:         layout.Mode == productlayout.ModePortable,
		credentialLayout: &layout,
	}, nil
}

func constructProductionSystem(ctx context.Context, logger *slog.Logger, productVersion, buildID string, service *productlayout.Layout) (*composedRuntime, error) {
	if logger == nil {
		return nil, errors.New("sidraviad: logger is required")
	}
	if ctx == nil {
		return nil, errors.New("sidraviad: context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sidraviad: context cancelled: %w", err)
	}
	if productVersion == "" {
		return nil, errors.New("sidraviad: ProductVersion is required")
	}
	if buildID == "" {
		return nil, errors.New("sidraviad: BuildID is required")
	}

	if service != nil {
		options := launchcontract.WindowsService()
		options.LogLevel = "info"
		if err := options.Validate(); err != nil {
			return nil, &runtimeFailure{"parse_launch", err}
		}
		dir := service.InstitutionProfilesDirectory
		if service.Mode != productlayout.ModeInstalled || !service.Namespace.IsProduction() || !filepath.IsAbs(dir) || dir != filepath.Join(service.ExecutableDirectory, "institution-profiles") {
			return nil, errors.New("sidraviad: invalid service profile layout")
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, errors.Join(errors.New("sidraviad: missing service profiles directory"), err)
		}
		paths := defaultPaths{profiles: dir, configurations: service.ConfigurationsPath, credentialLayout: service}
		return composeProductionRuntime(ctx, logger, productVersion, buildID, options, paths, nil)
	}
	launchOptions, err := launchFromEnvironment()
	if err != nil {
		return nil, err
	}
	var owner desktopowner.Watcher
	if launchOptions.Mode == launchcontract.ModeDesktop {
		owner, err = desktopowner.Open(launchOptions.DesktopOwnerPID, launchOptions.DesktopOwnerStart)
		if err != nil {
			return nil, fmt.Errorf("sidraviad: open desktop owner: %w", err)
		}
	}
	packageMode := ""
	if launchOptions.Mode == launchcontract.ModeSystemd {
		packageMode = os.Getenv(launchcontract.EnvSystemdPackage)
		if packageMode != string(productlayout.ModeInstalled) && packageMode != string(productlayout.ModePortable) {
			return nil, errors.New("sidraviad: user service requires a registered package layout")
		}
	}
	paths, err := deriveLaunchPaths(launchOptions.Namespace, packageMode)
	if err != nil {
		if owner != nil {
			_ = owner.Close()
		}
		return nil, &runtimeFailure{"resolve_layout", err}
	}

	if err := configureServiceSwitch(&launchOptions, paths); err != nil {
		if owner != nil {
			_ = owner.Close()
		}
		return nil, err
	}

	rt, err := composeProductionRuntime(ctx, logger, productVersion, buildID, launchOptions, paths, owner)
	if err != nil && owner != nil {
		err = errors.Join(err, owner.Close())
	}
	return rt, err
}

func composeProductionRuntime(ctx context.Context, logger *slog.Logger, productVersion, buildID string, launchOptions launchcontract.Options, paths defaultPaths, owner desktopowner.Watcher) (*composedRuntime, error) {
	onUnprotected := newStorageProtectionWarning(logger)
	// The endpoint owns any portable runtime-record fallback. Credentials
	// always use a protected store, including in portable installations.
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{
		OnPostCommitDiagnostic: newPostCommitDiagnosticWarning(logger),
	})
	if err != nil {
		return nil, fmt.Errorf("sidraviad: create protected credential file store: %w", err)
	}

	hostInfo, err := environment.ReadSystemHostInformation()
	if err != nil {
		return nil, fmt.Errorf("sidraviad: read host information: %w", err)
	}

	observer := environment.NewSystemObserver(logger)

	token, err := host.GenerateToken()
	if err != nil {
		return nil, fmt.Errorf("sidraviad: generate token: %w", err)
	}

	return composeObjectGraphWithLaunchOptions(ctx, store, paths, hostInfo, observer, host.Run, token, productVersion, buildID, logger, launchOptions, owner, onUnprotected)
}

func composeObjectGraph(
	ctx context.Context,
	store securefile.SensitiveStore,
	paths defaultPaths,
	hostInfo environment.SystemHostInformation,
	observer environment.Observer,
	hostRunner func(context.Context, host.Config) error,
	token string,
	productVersion string,
	buildID string,
	logger *slog.Logger,
	unprotectedCallbacks ...func(),
) (*composedRuntime, error) {
	return composeObjectGraphWithLaunchOptions(ctx, store, paths, hostInfo, observer, hostRunner, token, productVersion, buildID, logger, launchcontract.Headless(), nil, unprotectedCallbacks...)
}

func composeObjectGraphWithLaunchOptions(
	ctx context.Context,
	store securefile.SensitiveStore,
	paths defaultPaths,
	hostInfo environment.SystemHostInformation,
	observer environment.Observer,
	hostRunner func(context.Context, host.Config) error,
	token string,
	productVersion string,
	buildID string,
	logger *slog.Logger,
	launchOptions launchcontract.Options,
	desktopOwner desktopowner.Watcher,
	unprotectedCallbacks ...func(),
) (*composedRuntime, error) {
	if ctx == nil {
		return nil, errors.New("sidraviad: context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sidraviad: context cancelled: %w", err)
	}
	service := launchOptions.OwnedByWindowsService()
	if service && (paths.portable || paths.runtimeInfo != "" || paths.credentialLayout == nil) {
		return nil, errors.New("sidraviad: service cannot open a user runtime")
	}
	if store == nil {
		return nil, errors.New("sidraviad: store is required")
	}
	if observer == nil {
		return nil, errors.New("sidraviad: observer is required")
	}
	if hostRunner == nil {
		return nil, errors.New("sidraviad: host runner is required")
	}
	if token == "" {
		return nil, errors.New("sidraviad: token is required")
	}
	if productVersion == "" || buildID == "" {
		return nil, errors.New("sidraviad: product version and build ID are required")
	}
	if logger == nil {
		return nil, errors.New("sidraviad: logger is required")
	}
	if err := launchOptions.Validate(); err != nil {
		return nil, fmt.Errorf("sidraviad: launch options: %w", err)
	}
	namespace, err := productlayout.NewNamespace(launchOptions.Namespace)
	if err != nil {
		return nil, fmt.Errorf("sidraviad: runtime namespace: %w", err)
	}
	if launchOptions.Mode == launchcontract.ModeDesktop && desktopOwner == nil {
		return nil, errors.New("sidraviad: desktop owner watcher is required")
	}
	if launchOptions.Mode != launchcontract.ModeDesktop && desktopOwner != nil {
		return nil, errors.New("sidraviad: independent daemon cannot have desktop owner watcher")
	}
	if hostInfo.HostName == "" {
		return nil, errors.New("sidraviad: host name is required")
	}
	var onUnprotected func()
	if len(unprotectedCallbacks) > 0 {
		onUnprotected = unprotectedCallbacks[0]
	}
	for _, entry := range []struct{ name, path string }{
		{"profiles", paths.profiles},
		{"configurations", paths.configurations},
	} {
		if entry.path == "" || !filepath.IsAbs(entry.path) || filepath.Clean(entry.path) != entry.path {
			return nil, fmt.Errorf("sidraviad: %s path must be absolute and clean", entry.name)
		}
	}

	if !service && (!filepath.IsAbs(paths.runtimeInfo) || filepath.Clean(paths.runtimeInfo) != paths.runtimeInfo) {
		return nil, errors.New("sidraviad: runtime info path must be absolute and clean")
	}
	registry, err := newProtocolRegistry()
	if err != nil {
		return nil, err
	}
	networkTrace := newNetworkTraceRecorder(logger)
	application, err := app.Open(ctx, store, app.Paths{
		Configurations:   paths.configurations,
		Profiles:         paths.profiles,
		CredentialLayout: paths.credentialLayout,
	}, registry, hostInfo, supervisor.Dependencies{
		RetryPolicy:                session.NewDefaultRetryPolicy(),
		RetryScheduler:             session.NewTimerRetryScheduler(),
		Diagnostics:                newSessionDiagnostics(logger),
		ProtocolDiagnosticsFactory: protocolDiagnosticsFactoryWithTrace(logger, networkTrace),
	}, productVersion, buildID, launchOptions, logger)
	if err != nil {
		return nil, err
	}

	var stopCh chan struct{}
	var responseCommitted func(string)
	if !service {
		stopCh = make(chan struct{}, 1)
		var stopOnce sync.Once
		responseCommitted = func(method string) {
			// Stop only after the IPC response commits. SCM is the sole
			// lifetime owner for a Windows service.
			if method == contract.MethodDaemonStop || (method == contract.MethodUpdateCommit && launchOptions.Mode == launchcontract.ModeHeadless) {
				stopOnce.Do(func() { stopCh <- struct{}{} })
			}
		}
	}
	srv, err := server.NewServer(token, buildID, application.HandleIPC, logger, responseCommitted, application)
	if err != nil {
		return nil, closeAfterCompositionFailure(application, fmt.Errorf("sidraviad: create ipc server: %w", err))
	}

	hostCfg := host.Config{WindowsService: service, ProductVersion: productVersion, BuildID: buildID, ServeLocal: srv.ServeLocal}
	if !service {
		hostCfg.Token = token
		hostCfg.Namespace = namespace
		hostCfg.RuntimeInfoPath = paths.runtimeInfo
		hostCfg.Handler = http.HandlerFunc(srv.ServeHTTP)
		hostCfg.AllowUnsupportedProtectionFallback = paths.portable
		hostCfg.OnUnprotected = onUnprotected
		hostCfg.OnPostCommitDiagnostic = newPostCommitDiagnosticWarning(logger)
	}
	return &composedRuntime{
		observer:       observer,
		snapshotSink:   application,
		startup:        application,
		shutdown:       application,
		ipcShutdown:    srv,
		hostCfg:        hostCfg,
		hostRunner:     hostRunner,
		logger:         logger,
		productVersion: productVersion,
		buildID:        buildID,
		launchOptions:  launchOptions,
		desktopOwner:   desktopOwner,
		stopCh:         stopCh,
		networkTrace:   networkTrace,
	}, nil
}

func closeAfterCompositionFailure(shutdown shutdownBoundary, cause error) error {
	closeErr := shutdown.Close()
	shutdown.Wait()
	if closeErr != nil {
		return errors.Join(cause, fmt.Errorf("sidraviad: supervisor close after composition failure: %w", closeErr))
	}
	return cause
}

func newProtocolRegistry() (*protocol.AuthenticationProtocolRegistry, error) {
	factory := drcom520d.NewFactory()
	primary := drcom521d.NewFactory()
	if err := auth.CheckDrivers(factory.ProtocolID(), primary.ProtocolID()); err != nil {
		return nil, fmt.Errorf("sidraviad: match protocol descriptions and drivers: %w", err)
	}
	registry, err := protocol.NewAuthenticationProtocolRegistry(factory, primary)
	if err != nil {
		return nil, fmt.Errorf("sidraviad: create protocol registry: %w", err)
	}

	return registry, nil
}

func launchFromEnvironment() (launchcontract.Options, error) {
	launchOptions, err := launchcontract.Parse(
		os.Getenv(launchcontract.EnvMode),
		os.Getenv(launchcontract.EnvDesktopOwnerPID),
		os.Getenv(launchcontract.EnvNamespace),
	)
	if err != nil {
		return launchcontract.Options{}, &runtimeFailure{"parse_launch", fmt.Errorf("sidraviad: parse launch options: %w", err)}
	}
	// A user manager may inherit unrelated launch settings even for existing units.
	if launchOptions.Mode != launchcontract.ModeSystemd {
		launchOptions.SessionMode = contract.SessionMode(os.Getenv(launchcontract.EnvSessionMode))
		launchOptions.MSIRecoveryOperation = os.Getenv(launchcontract.EnvMSIRecoveryOperation)
	}
	launchOptions.SkipAutoLogin = os.Getenv(launchcontract.EnvSkipAutoLogin) == "1"
	if launchOptions.Mode == launchcontract.ModeDesktop {
		launchOptions.DesktopOwnerStart = os.Getenv(launchcontract.EnvDesktopOwnerStart)
	}
	if err := launchOptions.Validate(); err != nil {
		return launchcontract.Options{}, &runtimeFailure{"parse_launch", err}
	}
	launchOptions.LogLevel = os.Getenv(launchcontract.EnvLogLevel)
	if launchOptions.LogLevel == "" {
		launchOptions.LogLevel = "debug"
	}
	return launchOptions, nil
}
