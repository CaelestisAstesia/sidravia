package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/terminal"

	"sidravia/internal/ipc/contract"
)

func issueText(result contract.DaemonIssuesResult) string {
	for _, issue := range result.Issues {
		if issue.Code != contract.ErrorCodeConfigurationAutoLoginConflict || len(issue.ConfigurationIDs) < 2 {
			continue
		}
		return "多份配置启用了自动登录（" + strings.Join(issue.ConfigurationIDs, "、") + "）。请用 sidraviactl config update <ID> --auto-login false 取消多余选项，再按需启动认证。"
	}
	return ""
}

func queryIssues(ctx context.Context, conn daemonctl.Client) (contract.DaemonIssuesResult, error) {
	var result contract.DaemonIssuesResult
	reply, err := conn.Call(ctx, contract.MethodDaemonIssues, json.RawMessage("{}"))
	if err != nil {
		return result, err
	}
	if !reply.OK {
		if reply.Error != nil && reply.Error.Code == contract.ErrorCodeUnknownMethod {
			return result, errIssuesUnsupported
		}
		return result, errors.New("issues unavailable")
	}
	return contract.DecodeDaemonIssues(reply.Result)
}

var errIssuesUnsupported = errors.New("daemon does not support issues")

func businessCommand(args []string) bool {
	if len(args) < 2 || slices.Contains(args, "--help") || slices.Contains(args, "-h") || (args[0] == "auth" && args[1] == "watch") {
		return false
	}
	switch args[0] {
	case "daemon", "auth", "config", "compose", "profile", "network", "diagnostics", "integration", "cleanup", "update":
		return true
	}
	return false
}

// Supplemental notices never start a daemon or change the business exit code.
func commandIssues(ctx context.Context, identity daemonctl.Identity, args []string, businessErr error, output io.Writer) error {
	if !businessCommand(args) {
		return businessErr
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := daemonctl.ConnectExistingForMutation(ctx, identity)
	if err != nil {
		return businessErr
	}
	defer conn.Close()
	snapshot, err := queryIssues(ctx, conn)
	if err != nil {
		return businessErr
	}
	message := issueText(snapshot)
	if message == "" {
		return businessErr
	}
	var code terminal.IPCFailure
	if errors.As(businessErr, &code) && string(code) == contract.ErrorCodeConfigurationAutoLoginConflict {
		return terminal.Failure(message, businessErr)
	}
	fmt.Fprintln(output, message)
	return businessErr
}

// The session subscription owns its transport; use a separate read-only stream
// for issues and close it before the foreground watch returns.
type watchNotices struct {
	generation [sha256.Size]byte
	last       string
	revision   uint64
}

func (notices *watchNotices) observe(ctx context.Context, identity daemonctl.Identity, out io.Writer) {
	var conn daemonctl.GenerationConnection
	defer func() {
		if conn.Client != nil {
			conn.Close()
		}
	}()
	for ctx.Err() == nil {
		call, cancel := context.WithTimeout(ctx, time.Second)
		var err error
		if conn.Client == nil {
			conn, err = daemonctl.ConnectExistingForIssueWatch(call, identity)
		}
		if err == nil {
			var result contract.DaemonIssuesResult
			result, err = queryIssues(call, conn)
			if err == nil {
				notices.display(conn.Generation, result, out)
			}
		}
		cancel()
		if err != nil && conn.Client != nil {
			conn.Close()
			conn = daemonctl.GenerationConnection{}
		}
		if errors.Is(err, errIssuesUnsupported) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (notices *watchNotices) display(generation [sha256.Size]byte, result contract.DaemonIssuesResult, out io.Writer) {
	if generation != notices.generation {
		*notices = watchNotices{generation: generation}
	}
	message := issueText(result)
	if message != "" && (message != notices.last || result.Revision != notices.revision) {
		fmt.Fprintln(out, message)
	}
	if message == "" && notices.last != "" {
		fmt.Fprintln(out, "自动登录配置冲突已解除。")
	}
	notices.last, notices.revision = message, result.Revision
}
