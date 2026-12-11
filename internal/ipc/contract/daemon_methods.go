package contract

import (
	"encoding/json"
	"errors"
)

// MethodDaemonStatus is the method name for daemon status queries.
const MethodDaemonStatus = "daemon.status"

// MethodDaemonStop is the method name for a committed daemon stop request.
const MethodDaemonStop = "daemon.stop"

// SessionMode is independent of the daemon process lifecycle. The zero value
// represents the omitted legacy single-session field after identity validation.
type SessionMode string

const (
	SessionSingle SessionMode = "single"
	SessionMulti  SessionMode = "multi"
)

var ErrUnsupportedSessionMode = errors.New("unsupported session mode")

func (m *SessionMode) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.Join(ErrUnsupportedSessionMode, err)
	}
	switch SessionMode(value) {
	case SessionSingle, SessionMulti:
		*m = SessionMode(value)
		return nil
	default:
		return ErrUnsupportedSessionMode
	}
}

// DaemonModeWindowsService identifies a daemon owned by Windows SCM. It is not
// a valid child launch mode or an ordinary desktop daemon discovery target.
const DaemonModeWindowsService = "windows_service"

// StatusResult is the result of a daemon.status request.
type StatusResult struct {
	SessionMode       SessionMode `json:"sessionMode,omitempty"`
	LogLevel          string      `json:"logLevel,omitempty"`
	ProductVersion    string      `json:"productVersion"`
	BuildID           string      `json:"buildId"`
	PID               int         `json:"pid"`
	Status            string      `json:"status"`
	Mode              string      `json:"mode"`
	DesktopOwnerStart string      `json:"desktopOwnerStart,omitempty"`
	DesktopOwnerPID   *int        `json:"desktopOwnerPid,omitempty"`
}

// DaemonStopResult is the typed result of a daemon.stop request. The daemon
// only acknowledges that stopping has begun; the client polls until the old
// runtime generation is unreachable.
type DaemonStopResult struct {
	Status string `json:"status"`
}

// MarshalDaemonStopResult encodes a DaemonStopResult as JSON.
func MarshalDaemonStopResult(result DaemonStopResult) (json.RawMessage, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// MarshalStatusResult encodes a StatusResult as JSON.
func MarshalStatusResult(result StatusResult) (json.RawMessage, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}
