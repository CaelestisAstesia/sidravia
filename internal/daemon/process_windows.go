package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/winservice"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
)

// RunWindowsService is called inside the SCM dispatcher's service callback.
func RunWindowsService(ctx context.Context, productVersion, buildID string, onReady func()) int {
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
	return runProcess(ctx, productVersion, buildID, func() (code int) {
		// Identity verification and directory access both run inside the
		// installation gate. No caller-supplied configuration path is accepted.
		logger := newDaemonLogger(os.Stderr, slog.LevelInfo)
		operator, err := winservice.ServiceOperator()
		if err != nil {
			reportFatal(logger, eventDaemonStartFailed, msgDaemonStartFailed, "service_identity", err)
			return 1
		}
		paths, err := productlayout.ResolveServiceData(operator)
		if err != nil {
			reportFatal(logger, eventDaemonStartFailed, msgDaemonStartFailed, "resolve_layout", err)
			return 1
		}
		// Pin the service root and operators parent before creating the SID leaf.
		for _, path := range []string{paths.PreviousCatalog(true), filepath.Join(filepath.Dir(filepath.Dir(paths.ConfigurationsPath)), ".directory"), paths.ConfigurationsPath} {
			release, err := securefile.PinPrivateFileDirectory(path)
			if err != nil {
				reportFatal(logger, eventDaemonStartFailed, msgDaemonStartFailed, "service_storage", err)
				return 1
			}
			// Release only after the server, supervisor and credential cleanup
			// have finished. Also unwind failed composition before leaving the gate.
			defer func() {
				if err := release(); err != nil {
					reportFatal(logger, eventDaemonRuntimeFailed, msgDaemonRuntimeFailed, "release_service_storage", err)
					code = 1
				}
			}()
		}
		return runMainWith(ctx, logger, func(ctx context.Context, logger *slog.Logger) (runtimeLike, error) {
			rt, err := constructProductionSystem(ctx, logger, productVersion, buildID, &paths)
			if err != nil {
				return nil, err
			}
			rt.hostCfg.ServiceOperator = operator
			rt.hostCfg.OnReady = onReady
			return rt, nil
		})
	})
}
