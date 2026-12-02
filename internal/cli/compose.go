package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/terminal"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/ipc/contract"
)

func newComposeCommand(identity daemonctl.Identity) *cobra.Command {
	cmd := &cobra.Command{Use: "compose", Short: "按配置清单管理多路认证", Args: cobra.NoArgs, RunE: showCommandHelp}
	for _, action := range []string{"up", "down"} {
		var path string
		child := &cobra.Command{Use: action, Short: map[string]string{"up": "启动清单中的全部配置", "down": "停止清单中的全部配置"}[action], Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error {
			if path == "" {
				return errCommandUsage
			}
			file, err := os.Open(path)
			if err != nil {
				return wrapCommandOperation(errors.New("无法打开组合配置文件"))
			}
			ids, err := readCompose(file)
			file.Close()
			if err != nil {
				return wrapCommandOperation(err)
			}
			ctx, cancel := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			return wrapCommandOperation(runCompose(ctx, identity, action, ids, c.OutOrStdout()))
		}}
		child.Flags().StringVarP(&path, "file", "f", "", "包含 configurations 数组的 JSON 文件")
		cmd.AddCommand(child)
	}
	return cmd
}

func readCompose(r io.Reader) ([]connectionconfig.ID, error) {
	data, err := jsondoc.ReadLimited(r, 1<<20)
	var fields map[string]json.RawMessage
	var ids []connectionconfig.ID
	if err != nil || jsondoc.DecodeStrict(data, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["configurations"], &ids) != nil || len(ids) == 0 {
		return nil, errors.New("组合文件需要一个非空的 configurations 数组")
	}
	seen := make(map[connectionconfig.ID]bool, len(ids))
	for _, id := range ids {
		if !id.Valid() || seen[id] {
			return nil, errors.New("组合配置 ID 无效或重复")
		}
		seen[id] = true
	}
	return ids, nil
}

type memberResult struct {
	ConfigurationID string `json:"configurationId"`
	Outcome         string `json:"outcome"`
	SessionID       string `json:"sessionId,omitempty"`
	ErrorCode       string `json:"errorCode,omitempty"`
}

func operateMember(ctx context.Context, conn daemonctl.Client, action string, id string) memberResult {
	result := memberResult{ConfigurationID: id}
	payload, _ := json.Marshal(contract.ConfigurationIDPayload{ConfigurationID: id})
	method := contract.MethodSessionStopConfiguration
	if action == "up" {
		method = contract.MethodSessionStartConfiguration
	}
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := conn.Call(call, method, payload)
	if err != nil {
		result.Outcome = "unconfirmed"
		return result
	}
	if !response.OK {
		result.Outcome = "failed"
		if response.Error != nil {
			result.ErrorCode = response.Error.Code
		}
		return result
	}
	if action == "up" {
		parsed, err := contract.DecodeSessionStartResult(response.Result)
		if err == nil && parsed.Session.ConfigurationID == id {
			result.Outcome = parsed.Outcome
			result.SessionID = parsed.Session.AuthenticationSessionID
			return result
		}
	} else {
		var parsed contract.ConfigurationStopResult
		if jsondoc.DecodeStrict(response.Result, &parsed) == nil && parsed.ConfigurationID == id && (parsed.Outcome == "stopped" || parsed.Outcome == "already_stopped") {
			result.Outcome = parsed.Outcome
			result.SessionID = parsed.SessionID
			return result
		}
	}
	result.Outcome = "unconfirmed"
	return result
}

func runCompose(ctx context.Context, identity daemonctl.Identity, action string, ids []connectionconfig.ID, out io.Writer) error {
	connect, err := daemonctl.AdvancedConnections(ctx, identity, action == "up")
	absent := action == "down" && errors.Is(err, daemonctl.ErrDaemonStopped)
	unavailable := action == "down" && errors.Is(err, daemonctl.ErrConnectionUnavailable)
	if err != nil && !absent && !unavailable {
		return daemonCommandError("status", err)
	}
	report := struct {
		Results   []memberResult `json:"results"`
		Succeeded int            `json:"succeeded"`
		Failed    int            `json:"failed"`
	}{Results: make([]memberResult, len(ids))}
	// One request stream per member, all bound to the same verified daemon
	// generation. A slow credential lookup cannot monopolize the other lanes.
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(len(ids), 4) {
		workers.Go(func() {
			for index := range jobs {
				id := string(ids[index])
				result := memberResult{ConfigurationID: id, Outcome: "not_dispatched"}
				if absent {
					result.Outcome = "already_stopped"
				} else if !unavailable && ctx.Err() == nil {
					conn, err := connect(ctx)
					if err == nil {
						if ctx.Err() == nil {
							result = operateMember(ctx, conn, action, id)
						}
						conn.Close()
					}
				}
				report.Results[index] = result
			}
		})
	}
	for i := range ids {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	for _, result := range report.Results {
		switch result.Outcome {
		case "unconfirmed", "failed", "not_dispatched":
			report.Failed++
		default:
			report.Succeeded++
		}
	}
	if err := json.NewEncoder(out).Encode(report); err != nil {
		return err
	}
	if unavailable {
		return terminal.Failure("后台可能正在启动或暂不可达，尚未发送停止请求，请确认后台状态后重试。", err)
	}
	if report.Failed != 0 {
		return errors.New("部分配置未完成，请核对逐项结果")
	}
	return nil
}
