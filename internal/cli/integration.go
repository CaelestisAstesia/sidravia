package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/spf13/cobra"

	"sidravia/internal/background/management/servicecommand"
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

func newIntegrationCommand(out io.Writer, invoke func(context.Context, []string) ([]byte, error)) *cobra.Command {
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
	if len(servicecommand.Actions()) != 0 {
		group.AddCommand(newServiceCommand(out, invoke))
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
