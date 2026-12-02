package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"sidravia/internal/cli/internal/authcmd"
	connectionconfig "sidravia/internal/connection/config"
)

func newAuthCommand(deps commandDependencies) *cobra.Command {
	auth := &cobra.Command{
		Use:   "auth",
		Short: "管理认证 Session",
		Args:  cobra.NoArgs,
		RunE:  showCommandHelp,
	}
	auth.AddCommand(
		newNoArgsCommand("list", "列出 Session", deps.authList),
		newNoArgsCommand("watch", "持续查看已有 daemon 的最新 Session 与网络状态", func() error {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if deps.authWatch == nil {
				return errors.New("状态监听不可用")
			}
			return deps.authWatch(ctx)
		}),
		newAuthStartCommand(deps),
		newConfigSessionCommand(deps, "status", "显示 Session 状态", deps.authStatus),
		newSessionCommand("business", "显示服务器账户统计及最近文字通知（只读）", deps.authBusiness),
		newConfigSessionCommand(deps, "stop", "停止 Session", deps.authStop),
		newConfigSessionCommand(deps, "restart", "重启 Session", deps.authRestart),
		newConfigSessionCommand(deps, "remove", "删除 Session", deps.authRemove),
	)
	return auth
}

func newAuthStartCommand(deps commandDependencies) *cobra.Command {
	return &cobra.Command{
		Use:                "start",
		Short:              "启动一次性认证 Session",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isHelpRequest(args) {
				return wrapCommandOperation(renderHelpCompletion(cmd))
			}
			options, err := authcmd.ParseStart(args)
			if err != nil {
				return err
			}
			return wrapCommandOperation(deps.authStart(options))
		},
	}
}

func newConfigSessionCommand(deps commandDependencies, name, description string, operation func(string) error) *cobra.Command {
	cmd := newSessionCommand(name, description, operation)
	run := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if len(args) == 2 && args[0] == "--config" {
			if !connectionconfig.ID(args[1]).Valid() {
				return errCommandUsage
			}
			return wrapCommandOperation(configurationSessionAction(c.Context(), deps.identity, name, args[1], c.OutOrStdout()))
		}
		return run(c, args)
	}
	return cmd
}

func newSessionCommand(name string, description string, operation func(string) error) *cobra.Command {
	return &cobra.Command{
		Use:                name,
		Short:              description,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isHelpRequest(args) {
				return wrapCommandOperation(renderHelpCompletion(cmd))
			}
			sessionID, err := parseSessionID(args)
			if err != nil {
				return errCommandUsage
			}
			return wrapCommandOperation(operation(sessionID))
		},
	}
}

func parseSessionID(args []string) (string, error) {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return "", errCommandUsage
	}
	return args[0], nil
}
