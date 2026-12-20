// Package servicecommand defines the request values and JSON result shared
// by the manager executable and its clients.
package servicecommand

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"

	"sidravia/internal/installation/userservice"
)

// Request describes an explicit service action. Login startup is
// managed separately unless a mode change has to migrate an existing intent.
type Request struct {
	Action           string
	OwnerPID         int
	InterruptSession bool
	LogLevel         string
}

var ErrInvalidRequest = errors.New("invalid service action")

// Response is the versioned manager process receipt. It identifies
// the confirmed service by PID without returning its IPC credentials.
type Response struct {
	Version   int                      `json:"version"`
	OK        bool                     `json:"ok"`
	Code      string                   `json:"code"`
	State     userservice.ServiceState `json:"userService"`
	DaemonPID int                      `json:"daemonPid,omitempty"`
}

// Actions is the command surface shared by CTL and the manager. Installation
// ownership and caller authorization are checked at execution time.
func Actions() []string {
	switch runtime.GOOS {
	case "linux":
		return []string{"status", "register", "replace", "unregister", "start", "stop", "restart", "enable", "disable", "linger-on", "linger-off", "takeover", "release", "recover", "discard", "discard-damaged"}
	case "windows":
		return []string{"status", "start", "stop"}
	default:
		return nil
	}
}

// Decode checks both the manager exit status and its versioned receipt.
func Decode(data []byte, success bool) (Response, error) {
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		return Response{}, err
	}
	if r.Version != 1 || r.Code == "" || r.OK != (r.Code == "ok") || r.OK != success {
		return Response{}, errors.New("inconsistent service receipt")
	}
	return r, nil
}

// RestartFailureMessage exposes only known levels, never manager diagnostics.
func (result Response) RestartFailureMessage() string {
	state := result.State
	configured, running := state.ConfiguredLogLevel, state.RunningLogLevel
	if configured != "info" && configured != "debug" && configured != "trace" {
		configured = "未知"
	}
	if running != "info" && running != "debug" && running != "trace" {
		running = "未知"
		if state.RegistrationKnown && !state.Running {
			running = "后台已停止"
		}
	}
	return fmt.Sprintf("用户服务日志等级未确认。已保存等级为 %s，实际运行等级为 %s。请检查用户服务状态后重试。", configured, running)
}
