// Package servicecommand defines the request values and JSON result shared
// by the manager executable and its clients.
package servicecommand

import (
	"errors"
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
