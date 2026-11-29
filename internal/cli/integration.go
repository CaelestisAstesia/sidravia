package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strconv"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
	"sidravia/internal/installation/shellintegration"
)

type integrationOperationError struct {
	message string
	cause   error
}

func (e *integrationOperationError) Error() string { return e.message }
func (e *integrationOperationError) Unwrap() error { return e.cause }
func integrationFailure(message string, cause error) error {
	return &integrationOperationError{message: message, cause: cause}
}

func newIntegrationCommand(out io.Writer, invoke func(context.Context, []string) ([]byte, error), identities ...daemonctl.Identity) *cobra.Command {
	group := &cobra.Command{Use: "integration", Short: "管理当前用户的系统集成"}
	run := func(args []string) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, _ []string) error {
			data, processErr := invoke(cmd.Context(), args)
			if len(data) == 0 {
				if processErr != nil {
					return wrapCommandOperation(processErr)
				}
				return wrapCommandOperation(errors.New("维护工具返回了空结果。"))
			}
			var r shellintegration.Result
			if err := json.Unmarshal(data, &r); err != nil || r.Version != 1 || r.Code == "" {
				return wrapCommandOperation(integrationFailure("维护工具返回了无效结果。", err))
			}
			// Encode only our public result fields, never arbitrary child output.
			if err := json.NewEncoder(out).Encode(r); err != nil {
				return err
			}
			if processErr != nil || !r.OK {
				return wrapCommandOperation(integrationFailure(fmt.Sprintf("安装管理操作失败（%s）。", safeManagerCode(r.Code)), processErr))
			}
			return nil
		}
	}
	group.AddCommand(&cobra.Command{Use: "status", Short: "查询当前用户实际系统集成状态（JSON）", Args: cobra.NoArgs, RunE: run([]string{"status"})})
	path := &cobra.Command{Use: "path", Short: "管理当前用户命令入口"}
	for _, op := range []string{"enable", "disable"} {
		path.AddCommand(&cobra.Command{Use: op, Short: op + " 用户命令入口", Args: cobra.NoArgs, RunE: run([]string{"path", op})})
	}
	startup := &cobra.Command{Use: "autostart", Short: "管理登录时的自动启动"}
	startup.AddCommand(&cobra.Command{Use: "disable", Short: "关闭登录自启", Args: cobra.NoArgs, RunE: run([]string{"autostart", "disable"})})
	set := &cobra.Command{Use: "set", Short: "选择 GUI 与后台或仅后台"}
	for _, mode := range []string{"gui", "daemon"} {
		set.AddCommand(&cobra.Command{Use: mode, Short: "设置登录启动模式", Args: cobra.NoArgs, RunE: run([]string{"autostart", "set", mode})})
	}
	startup.AddCommand(set)
	if runtime.GOOS == "linux" {
		startup.AddCommand(&cobra.Command{Use: "reconcile", Hidden: true, Args: cobra.NoArgs, RunE: run([]string{"autostart", "reconcile"})})
	}
	group.AddCommand(path, startup)
	if runtime.GOOS == "linux" && len(identities) == 1 {
		service := &cobra.Command{Use: "service", Short: "管理 systemd 用户服务"}
		for _, action := range []string{"status", "register", "replace", "unregister", "start", "stop", "restart", "enable", "disable", "linger-on", "linger-off", "takeover", "release", "recover", "discard", "discard-damaged"} {
			var owner int
			var interrupt bool
			var logLevel string
			command := &cobra.Command{Use: action, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
				confirmed, _ := cmd.Flags().GetBool("yes")
				result, err := requestManagerService(cmd.Context(), invoke, management.ServiceRequest{
					Action: action, OwnerPID: owner, InterruptSession: interrupt, LogLevel: logLevel,
				}, confirmed)
				if outputErr := json.NewEncoder(out).Encode(result.State); outputErr != nil {
					return outputErr
				}
				if err != nil {
					message := "用户服务操作失败，请刷新并检查实际状态。"
					switch {
					case action == "restart" && result.Version == 1 && result.Code != "invalid_arguments":
						return wrapCommandOperation(serviceRestartFailure(result.State, err))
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
			if action == "discard" || action == "discard-damaged" {
				confirmed := false
				run := command.RunE
				if action == "discard" {
					command.Short = "放弃中断的安装更换并解除登记"
				} else {
					command.Short = "清除损坏的切换记录并保留当前登记"
				}
				command.Flags().BoolVar(&confirmed, "yes", false, "确认放弃恢复")
				command.RunE = func(cmd *cobra.Command, args []string) error {
					if !confirmed {
						return wrapCommandOperation(integrationFailure("请用 --yes 确认放弃恢复。", nil))
					}
					return run(cmd, args)
				}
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
		group.AddCommand(service)
	}
	return group
}
func safeManagerCode(code string) string {
	switch code {
	case "unsupported", "installation_busy", "invalid_arguments", "invalid_directory", "path_read_failed", "path_write_failed", "path_verify_failed", "integration_lock_failed", "scheduled_task_query_failed", "scheduled_task_conflict", "scheduled_task_verify_failed", "scheduled_task_operation_failed", "scheduled_task_response_invalid", "unsupported_release_script_host", "autostart_target_missing", "autostart_conflict", "autostart_verify_failed", "path_link_conflict":
		return code
	default:
		return "integration_failed"
	}
}

func requestManagerService(ctx context.Context, invoke func(context.Context, []string) ([]byte, error), request management.ServiceRequest, confirmDiscard bool) (management.ServiceResponse, error) {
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
	var result management.ServiceResponse
	data, err := invoke(ctx, args)
	if len(data) == 0 && err != nil {
		return result, err
	}
	if decodeErr := json.Unmarshal(data, &result); decodeErr != nil || result.Version != 1 || result.Code == "" ||
		result.OK != (result.Code == "ok") || (err == nil) != result.OK {
		return management.ServiceResponse{}, integrationFailure("维护工具返回了无效结果。", errors.Join(err, decodeErr))
	}
	return result, err
}
