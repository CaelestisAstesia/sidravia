package cli

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management/servicecommand"
)

// runGUIRestart refuses a foreign owner before sending any stop request.
func runGUIRestart(ctx context.Context, owner int, ownerStart, level string, ops daemonOperations, start guiBootstrapper, identity daemonctl.Identity, output io.Writer) error {
	if owner <= 0 || ownerStart == "" || (level != "info" && level != "debug" && level != "trace") {
		return invalidGUIBootstrapArguments(errCommandUsage)
	}
	result, err := ops.inspect()
	if err != nil {
		return classifyGUIBootstrapFailure(err)
	}
	if result.State == daemonctl.ProbeStopped {
		return guiBootstrap(ctx, identity, owner, output, start)
	}
	if result.State != daemonctl.ProbeReachable || !daemonctl.MatchesDesktopOwner(result.Status, owner, ownerStart) {
		return classifyGUIBootstrapFailure(daemonctl.ErrModeConflict)
	}
	if err := stopGeneration(ops, result.Info); err != nil {
		return classifyGUIBootstrapFailure(err)
	}
	return guiBootstrap(ctx, identity, owner, output, start)
}
func newGUIRestartCommand(identity daemonctl.Identity, output io.Writer) *cobra.Command {
	var ownerText, level string
	c := &cobra.Command{Use: "restart", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		owner, err := strconv.Atoi(ownerText)
		if err != nil || owner <= 0 || (level != "info" && level != "debug" && level != "trace") {
			return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
		}
		if registered, err := daemonctl.HasService(); err != nil || registered {
			if err != nil {
				return wrapCommandOperation(classifyGUIBootstrapFailure(err))
			}
			result, err := requestManagerService(cmd.Context(), invokeInstallationManager, servicecommand.Request{Action: "restart", LogLevel: level}, false)
			if err != nil {
				return wrapCommandOperation(newGUIBootstrapFailure("service_restart_unconfirmed", serviceRestartFailure(result, err).Error(), 17, err))
			}
			return wrapCommandOperation(guiBootstrap(cmd.Context(), identity, owner, output, func(daemonctl.Identity, int) (daemonctl.DesktopBootstrapResult, error) {
				confirmed, err := daemonctl.BootstrapManagedDesktop(identity, owner)
				if err == nil && (confirmed.Info.PID != result.DaemonPID || confirmed.Status.LogLevel != level) {
					err = unconfirmedGUIBootstrap(errors.New("registered generation changed after manager confirmation"))
				}
				return confirmed, err
			}))
		}
		ownerStart, err := daemonctl.VerifyDesktopOwner(owner)
		if err != nil {
			return wrapCommandOperation(classifyGUIBootstrapFailure(err))
		}
		start := func(id daemonctl.Identity, pid int) (daemonctl.DesktopBootstrapResult, error) {
			return daemonctl.BootstrapDesktopWithLogLevel(id, pid, level, true)
		}
		return wrapCommandOperation(runGUIRestart(cmd.Context(), owner, ownerStart, level, defaultDaemonOperations(cmd.Context(), identity), start, identity, output))
	}}
	c.Flags().StringVar(&ownerText, "owner-pid", "", "")
	c.MarkFlagRequired("owner-pid")
	c.Flags().StringVar(&level, "log-level", "debug", "")
	return c
}
