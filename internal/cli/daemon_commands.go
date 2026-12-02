package cli

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

func newDaemonCommand(deps commandDependencies) *cobra.Command {
	daemon := &cobra.Command{
		Use:   "daemon",
		Short: "管理本地 daemon 进程",
		Args:  cobra.NoArgs,
		RunE:  showCommandHelp,
	}
	daemon.AddCommand(
		&cobra.Command{
			Use:   "status",
			Short: "显示 daemon 状态",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				return wrapCommandOperation(daemonCommandError("status", deps.daemonStatus()))
			},
		},
		newDaemonStartCommand(deps),
		newNoArgsCommand("stop", "停止本地 daemon", func() error {
			return daemonCommandError("stop", deps.daemonStop())
		}),
		newDaemonLogLevelCommand("restart", "重启本地 daemon", func(level string) error {
			return daemonCommandError("restart", deps.daemonRestart(level))
		}),
	)
	return daemon
}

func newDaemonStartCommand(deps commandDependencies) *cobra.Command {
	cmd := &cobra.Command{Use: "start", Short: "启动本地 daemon", DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isHelpRequest(args) {
				return wrapCommandOperation(renderHelpCompletion(cmd))
			}
			pos := slices.Index(args, "--multi-session")
			if pos >= 0 {
				args = slices.Delete(slices.Clone(args), pos, pos+1)
			}
			level, err := parseDaemonLogLevel(args)
			if err != nil {
				return errCommandUsage
			}
			return wrapCommandOperation(daemonCommandError("start", deps.daemonStart(level, pos >= 0)))
		}}
	cmd.Flags().Bool("multi-session", false, "允许多份配置同时认证")
	return cmd
}

func newRetiredStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "status",
		Hidden: true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 0 {
				return errCommandUsage
			}
			return nil
		},
		RunE: func(*cobra.Command, []string) error {
			return errStatusMoved
		},
	}
}

func newDaemonLogLevelCommand(name string, description string, operation func(logLevel string) error) *cobra.Command {
	return &cobra.Command{
		Use:                name,
		Short:              description,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isHelpRequest(args) {
				return wrapCommandOperation(renderHelpCompletion(cmd))
			}
			logLevel, err := parseDaemonLogLevel(args)
			if err != nil {
				return errCommandUsage
			}
			return wrapCommandOperation(operation(logLevel))
		},
	}
}

func parseDaemonLogLevel(args []string) (string, error) {
	logLevel := ""
	logLevelSet := false
	for index := 0; index < len(args); {
		switch args[index] {
		case "--log-level":
			if logLevelSet || index+1 >= len(args) || args[index+1] == "" || strings.HasPrefix(args[index+1], "-") {
				return "", errCommandUsage
			}
			logLevel = args[index+1]
			logLevelSet = true
			index += 2
		default:
			return "", errCommandUsage
		}
	}
	switch logLevel {
	case "", "info", "debug", "trace":
		return logLevel, nil
	default:
		return "", errCommandUsage
	}
}
