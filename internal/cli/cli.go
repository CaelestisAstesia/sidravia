package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/logging"
	"sidravia/internal/cli/internal/authcmd"
	"sidravia/internal/cli/internal/configcmd"
	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	productlayout "sidravia/internal/installation/layout"
)

const commandUsage = "用法错误，请运行 sidraviactl help 查看帮助"

var (
	errCommandUsage = errors.New(commandUsage)
	errStatusMoved  = errors.New("命令已迁移，请使用 sidraviactl daemon status")
)

// Run executes the CLI with the given arguments.
func Run(args []string) error {
	return RunWithIdentity(args, "0.1.0-dev", "dev")
}

// RunWithIdentity executes the CLI using the immutable identity compiled into
// this client binary.
func RunWithIdentity(args []string, productVersion, buildID string) error {
	identity, err := daemonctl.NewIdentity(productVersion, buildID)
	if err != nil {
		if isGUIBootstrapPath(args) {
			return classifyGUIBootstrapFailure(err)
		}
		return err
	}
	ctx := context.Background()
	if operation := diagnosticCommand(args); operation != "" {
		ctx = logging.OpenCommand(ctx, io.Discard, "ctl")
		logger := logging.Process(ctx).With("operation", operation)
		logger.Info("开始客户端操作", "event", "client_operation_started")
		err = runCommandContext(ctx, args, defaultCommandDependencies(ctx, identity))
		if err != nil {
			code := "operation_failed"
			var failure *guiBootstrapFailure
			if errors.As(err, &failure) {
				code = failure.code
			}
			logger.Warn("客户端操作未完成", "event", "client_operation_failed", "reason_code", code, "exit_code", ExitCode(err))
		} else {
			logger.Info("客户端操作已返回", "event", "client_operation_finished")
		}
		return commandIssues(ctx, identity, args, err, os.Stderr)
	}
	err = runCommand(args, defaultCommandDependencies(ctx, identity))
	return commandIssues(ctx, identity, args, err, os.Stderr)
}

// WriteError writes a safe Chinese error line for err to w through the
// terminal.Presentation boundary and returns the terminal.Presentation write/restore error. The
// static prefix is followed by the error's own sanitized message; an
// underlying cause is never printed. Callers that already own a nonzero exit
// may ignore the returned reporting error so it cannot replace the business
// error.
func WriteError(w io.Writer, err error) error {
	if err == nil {
		return nil
	}
	var bootstrapFailure *guiBootstrapFailure
	if errors.As(err, &bootstrapFailure) {
		return writeGUIBootstrapFailure(w, bootstrapFailure)
	}
	if code := productlayout.Diagnostic(err); code != "" {
		err = fmt.Errorf("无法确认程序布局（%s）。请检查安装是否完整。", code)
	}
	p := terminal.NewPresentation(w)
	return p.Complete(terminal.ErrorLine(err))
}

// ExitCode returns the process exit code for a CLI result. Only the private
// GUI bootstrap contract has non-default codes; all other CLI failures retain
// the existing exit code 1.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var bootstrapFailure *guiBootstrapFailure
	if errors.As(err, &bootstrapFailure) {
		return bootstrapFailure.exitCode
	}
	return 1
}

type commandDependencies struct {
	identity          daemonctl.Identity
	daemonStatus      func() error
	daemonStart       func(logLevel string, multi bool) error
	daemonStop        func() error
	daemonRestart     func(logLevel string) error
	authStart         func(authcmd.StartOptions) error
	authStatus        func(string) error
	authBusiness      func(string) error
	authStop          func(string) error
	authRestart       func(string) error
	authRemove        func(string) error
	authList          func() error
	authWatch         func(context.Context) error
	profileList       func() error
	networkInterfaces func() error

	diagnosticsExport func(string, bool) error
	configList        func() error
	configShow        func(string) error
	configCreate      func(configcmd.CreateOptions) error
	configUpdate      func(configcmd.UpdateOptions) error
	configSetPassword func(configcmd.PasswordOptions) error
	configRemove      func(string, bool, bool) error
	guiBootstrap      guiBootstrapper
	output            io.Writer
}

func defaultCommandDependencies(ctx context.Context, identity daemonctl.Identity) commandDependencies {
	return commandDependencies{
		identity:      identity,
		daemonStatus:  func() error { return daemonStatus(identity) },
		daemonStart:   func(logLevel string, multi bool) error { return daemonStart(identity, logLevel, multi) },
		daemonStop:    func() error { return daemonStop(ctx, identity) },
		daemonRestart: func(logLevel string) error { return daemonRestart(ctx, identity, logLevel) },
		authStart:     func(options authcmd.StartOptions) error { return authcmd.Start(identity, options) },
		authStatus:    func(sessionID string) error { return authcmd.Status(identity, sessionID) },
		authBusiness: func(sessionID string) error {
			return authcmd.Business(identity, sessionID)
		},
		authStop:    func(sessionID string) error { return authcmd.Stop(identity, sessionID) },
		authRestart: func(sessionID string) error { return authcmd.Restart(identity, sessionID) },
		authRemove:  func(sessionID string) error { return authcmd.Remove(identity, sessionID) },
		authList:    func() error { return authcmd.List(daemonconn.ForObservation(identity), os.Stdout) },
		authWatch: func(ctx context.Context) error {
			var notices watchNotices
			return authcmd.Watch(ctx, daemonconn.ForObservation(identity), os.Stdout, os.Stderr, func(ctx context.Context) { notices.observe(ctx, identity, os.Stderr) })
		},
		profileList:       func() error { return profileList(identity) },
		networkInterfaces: func() error { return networkInterfaces(identity) },
		diagnosticsExport: func(path string, full bool) error {
			return diagnosticsExport(identity, path, full)
		},
		configList:        func() error { return configcmd.List(identity) },
		configShow:        func(id string) error { return configcmd.Show(identity, id) },
		configCreate:      func(options configcmd.CreateOptions) error { return configcmd.Create(identity, options) },
		configUpdate:      func(options configcmd.UpdateOptions) error { return configcmd.Update(identity, options) },
		configSetPassword: func(options configcmd.PasswordOptions) error { return configcmd.SetPassword(identity, options) },
		configRemove:      func(id string, yes, allow bool) error { return configcmd.Remove(identity, id, yes, allow) },
		guiBootstrap:      defaultGUIBootstrap,
		output:            os.Stdout,
	}
}

func diagnosticCommand(args []string) string {
	if len(args) < 2 {
		return ""
	}
	switch args[0] + " " + args[1] {
	case "gui bootstrap", "gui restart", "daemon start", "daemon stop", "daemon restart",
		"update check", "update download", "update apply", "update recover":
		return args[0] + "_" + args[1]
	default:
		return ""
	}
}

func runCommand(args []string, deps commandDependencies) error {
	return runCommandContext(context.Background(), args, deps)
}

func runCommandContext(ctx context.Context, args []string, deps commandDependencies) error {
	output := deps.output
	if output == nil {
		output = io.Discard
	}

	var helpErr error
	root := newRootCommand(deps, output, &helpErr)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		if helpErr != nil {
			return terminal.Failure("显示帮助", helpErr)
		}
		return nil
	}
	if isGUIBootstrapPath(args) {
		var operationErr *commandOperationError
		if errors.As(err, &operationErr) {
			return classifyGUIBootstrapFailure(operationErr.Unwrap())
		}
		return invalidGUIBootstrapArguments(err)
	}

	var operationErr *commandOperationError
	if errors.As(err, &operationErr) {
		return operationErr.Unwrap()
	}
	if errors.Is(err, errStatusMoved) {
		return errStatusMoved
	}
	return usageErrorFor(root, args)
}

type commandOperationError struct {
	err error
}

func (err *commandOperationError) Error() string {
	return err.err.Error()
}

func (err *commandOperationError) Unwrap() error {
	return err.err
}

func wrapCommandOperation(err error) error {
	if err == nil {
		return nil
	}
	return &commandOperationError{err: err}
}

func newRootCommand(deps commandDependencies, output io.Writer, helpErr *error) *cobra.Command {
	root := &cobra.Command{
		Use:           "sidraviactl",
		Short:         "Sidravia 命令行客户端",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          showCommandHelp,
	}
	root.SetOut(output)
	root.SetErr(io.Discard)
	root.DisableSuggestions = true
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(
		newPathsCommand(output), newDaemonCommand(deps),
		newAuthCommand(deps),
		newComposeCommand(deps.identity),
		newProfileCommand(deps.profileList),
		newNetworkCommand(deps.networkInterfaces),
		newDiagnosticsCommand(deps.diagnosticsExport),
		newConfigCommand(deps),
		newRetiredStatusCommand(),
		newGUICommand(deps.identity, output, deps.guiBootstrap),
		newIntegrationCommand(output, invokeInstallationManager),
		newCleanupCommand(output, invokeInstallationManager),
		newUpdateCommand(output, func(ctx context.Context, args []string) ([]byte, error) {
			return invokeUpdater(ctx, args, deps.identity)
		}),
	)
	root.SetHelpCommand(newHelpCommand(root))
	root.SetHelpFunc(func(c *cobra.Command, _ []string) {
		p := terminal.NewPresentation(c.OutOrStdout())
		*helpErr = p.Complete(renderHelp(p, c))
	})
	return root
}

func newNoArgsCommand(name string, description string, operation func() error) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: description,
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return wrapCommandOperation(operation())
		},
	}
}
