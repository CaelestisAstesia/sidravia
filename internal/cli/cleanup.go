package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/spf13/cobra"
)

type cleanupReply struct {
	Version      int      `json:"version"`
	OK           bool     `json:"ok"`
	Code         string   `json:"code"`
	Supported    bool     `json:"supported"`
	Categories   []string `json:"categories,omitempty"`
	Retained     []string `json:"retained,omitempty"`
	Confirmation string   `json:"confirmation,omitempty"`
}

func newCleanupCommand(out io.Writer, invoke func(context.Context, []string) ([]byte, error)) *cobra.Command {
	group := &cobra.Command{Use: "cleanup", Short: "清理当前用户的本机数据"}
	run := func(ctx context.Context, args ...string) (cleanupReply, error) {
		data, processErr := invoke(ctx, args)
		var reply cleanupReply
		if len(data) == 0 && processErr != nil {
			return reply, processErr
		}
		if json.Unmarshal(data, &reply) != nil || reply.Version != 1 || reply.Code == "" || reply.OK != (processErr == nil) {
			return cleanupReply{}, errors.New("维护工具返回了无效的清理结果。")
		}
		if !reply.OK {
			return reply, errors.New(cleanupMessage(reply.Code))
		}
		return reply, nil
	}
	printResult := func(reply cleanupReply, err error) error {
		if reply.Version == 1 {
			if printErr := json.NewEncoder(out).Encode(reply); printErr != nil {
				return wrapCommandOperation(printErr)
			}
		}
		if err != nil {
			return wrapCommandOperation(err)
		}
		return nil
	}

	group.AddCommand(&cobra.Command{Use: "status", Short: "查看清理范围（JSON）", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return printResult(run(cmd.Context(), "cleanup", "status"))
		}})
	var confirmation string
	apply := &cobra.Command{Use: "apply --confirm TOKEN", Short: "删除当前用户的配置、凭据和应用数据", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := hex.DecodeString(confirmation); err != nil || len(confirmation) != 64 {
				return wrapCommandOperation(errors.New("请先运行 sidraviactl cleanup status，再用 --confirm 传入本次预览的确认值。"))
			}
			return printResult(run(cmd.Context(), "cleanup", "apply", "--confirm", confirmation))
		}}
	apply.Flags().StringVar(&confirmation, "confirm", "", "本次清理预览中的 confirmation 值")
	group.AddCommand(apply)
	return group
}

func cleanupMessage(code string) string {
	switch code {
	case "unsupported":
		return "当前安装不支持本机数据清理。"
	case "cleanup_busy":
		return "后台或安装维护正在运行。请退出应用或停止后台后重试。"
	case "cleanup_preview_expired", "cleanup_scope_changed":
		return "清理范围发生变化。请重新查看清理范围。"
	case "cleanup_credentials_pending":
		return "凭据仍待清理。请检查密钥环并在解锁后重试。"
	case "cleanup_files_pending":
		return "部分文件仍待清理。请退出其他 Sidravia 窗口后重试。"
	case "cleanup_catalog_unavailable":
		return "无法读取配置目录。已保留待清理数据。"
	default:
		return "无法完成本机数据清理。"
	}
}
