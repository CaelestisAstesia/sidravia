package daemonctl

import (
	"encoding/json"
	"errors"
	"io"
	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/ipc/contract"
)

var ErrMultiSession = errors.New("multi-session daemon is managed by CTL")

var ErrInvalidDesktopReply = errors.New("desktop bootstrap confirmation failed")

type guiBootstrapSuccess struct {
	LogLevel       string `json:"logLevel,omitempty"`
	SchemaVersion  int    `json:"schemaVersion"`
	Endpoint       string `json:"endpoint"`
	Token          string `json:"token"`
	ProductVersion string `json:"productVersion"`
	BuildID        string `json:"buildId"`
	DaemonPID      int    `json:"daemonPid"`
	Mode           string `json:"mode"`
}

func WriteDesktopReply(output io.Writer, identity Identity, ownerPID int, result DesktopBootstrapResult) error {
	if result.Status.SessionMode == contract.SessionMulti {
		return ErrMultiSession
	}
	desktop := result.Status.Mode == string(launchcontract.ModeDesktop) &&
		result.Status.DesktopOwnerPID != nil && *result.Status.DesktopOwnerPID == ownerPID
	external := (result.Status.Mode == string(launchcontract.ModeHeadless) || result.Status.Mode == string(launchcontract.ModeSystemd)) && result.Status.DesktopOwnerPID == nil && result.Status.DesktopOwnerStart == ""
	if result.Status.ProductVersion != identity.ProductVersion || result.Status.BuildID != identity.BuildID ||
		(!desktop && !external) ||
		result.Status.PID <= 0 || result.Info.PID <= 0 || result.Status.PID != result.Info.PID {
		return ErrInvalidDesktopReply
	}
	value := guiBootstrapSuccess{LogLevel: result.Status.LogLevel, SchemaVersion: 1, Endpoint: result.Info.Endpoint, Token: result.Info.Token, ProductVersion: identity.ProductVersion, BuildID: identity.BuildID, DaemonPID: result.Status.PID, Mode: result.Status.Mode}
	return json.NewEncoder(output).Encode(value)
}
