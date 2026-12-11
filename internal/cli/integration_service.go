package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"sidravia/internal/background/management/servicecommand"
)

func newUserServiceCommand(out io.Writer, invoke func(context.Context, []string) ([]byte, error)) *cobra.Command {
	service := &cobra.Command{Use: "service", Short: "管理 systemd 用户服务"}
	for _, action := range []string{"status", "register", "replace", "unregister", "start", "stop", "restart", "enable", "disable", "linger-on", "linger-off", "takeover", "release", "recover", "discard", "discard-damaged"} {
		var owner int
		var interrupt bool
		var logLevel string
		var confirmed bool
		discard := action == "discard" || action == "discard-damaged"
		command := &cobra.Command{Use: action, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if discard && !confirmed {
				return wrapCommandOperation(integrationFailure("请用 --yes 确认放弃恢复。", nil))
			}
			result, err := requestManagerService(cmd.Context(), invoke, servicecommand.Request{
				Action: action, OwnerPID: owner, InterruptSession: interrupt, LogLevel: logLevel,
			}, confirmed)
			if outputErr := json.NewEncoder(out).Encode(result.State); outputErr != nil {
				return outputErr
			}
			if err != nil {
				message := "用户服务操作失败，请刷新并检查实际状态。"
				switch {
				case result.Code == "unsupported":
					message = "当前安装不支持用户服务操作（unsupported）。"
				case action == "restart" && result.Version == 1 && result.Code != "invalid_arguments":
					return wrapCommandOperation(serviceRestartFailure(result, err))
				case result.Code == "invalid_arguments":
					message = "用户服务参数无效。"
				case result.Code == "service_journal_damaged":
					message = "切换记录已损坏，无法自动恢复。确认放弃后运行 sidraviactl integration service discard-damaged --yes 清除记录。"
				case result.Code == "service_journal_unreadable":
					message = "无法读取或确认切换记录，请检查状态和用户服务目录后重试。"
				case result.Code == "service_recovery_required":
					message = "后台管理切换需要恢复，请运行 sidraviactl integration service recover。"
				case result.Code == "service_stop_unconfirmed":
					message = "后台未正常退出。请检查用户服务的实际状态和日志。"
				case result.Code == "service_conflict":
					message = "用户服务状态或运行身份冲突，请检查原后台状态后再重试。"
				}
				return wrapCommandOperation(integrationFailure(message, err))
			}
			return nil
		}}
		if discard {
			if action == "discard" {
				command.Short = "放弃中断的安装更换并解除登记"
			} else {
				command.Short = "清除损坏的切换记录并保留当前登记"
			}
			command.Flags().BoolVar(&confirmed, "yes", false, "确认放弃恢复")
		}
		if action == "takeover" || action == "release" {
			command.Flags().BoolVar(&interrupt, "interrupt-session", false, "确认中断一次性认证")
		}
		if action == "restart" {
			command.Flags().StringVar(&logLevel, "log-level", "", "重启后使用的日志等级（info、debug 或 trace）")
		}
		if action == "release" {
			command.Flags().IntVar(&owner, "owner-pid", 0, "接管后台的 GUI 进程")
		}
		service.AddCommand(command)
	}
	return service
}

func requestManagerService(ctx context.Context, invoke func(context.Context, []string) ([]byte, error), request servicecommand.Request, confirmDiscard bool) (servicecommand.Response, error) {
	args := []string{"service", request.Action}
	if request.OwnerPID != 0 {
		args = append(args, "--owner-pid", strconv.Itoa(request.OwnerPID))
	}
	if request.InterruptSession {
		args = append(args, "--interrupt-session")
	}
	if request.LogLevel != "" {
		args = append(args, "--log-level", request.LogLevel)
	}
	if confirmDiscard {
		args = append(args, "--yes")
	}
	var result servicecommand.Response
	data, err := invoke(ctx, args)
	if len(data) == 0 && err != nil {
		return result, err
	}
	if decodeErr := json.Unmarshal(data, &result); decodeErr != nil || result.Version != 1 || result.Code == "" ||
		result.OK != (result.Code == "ok") || (err == nil) != result.OK {
		return servicecommand.Response{}, integrationFailure("维护工具返回了无效结果。", errors.Join(err, decodeErr))
	}
	return result, err
}
