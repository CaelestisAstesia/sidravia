package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/logging"
	productlayout "sidravia/internal/installation/layout"
)

const (
	guiBootstrapSchemaVersion = 1

	guiBootstrapInvalidArgumentsCode = "invalid_arguments"
	guiBootstrapInvalidIdentityCode  = "invalid_client_identity"
	guiBootstrapUnsupportedCode      = "unsupported_platform"
	guiBootstrapModeConflictCode     = "mode_conflict"
	guiBootstrapIncompatibleCode     = "incompatible_build"
	guiBootstrapUnconfirmedCode      = "startup_unconfirmed"
	guiBootstrapFailedCode           = "bootstrap_failed"
	guiBootstrapOutputFailedCode     = "output_failed"
)

type guiBootstrapFailure struct {
	code     string
	message  string
	exitCode int
	cause    error
}

func (err *guiBootstrapFailure) Error() string { return err.message }
func (err *guiBootstrapFailure) Unwrap() error { return err.cause }

type guiBootstrapFailureDocument struct {
	SchemaVersion int `json:"schemaVersion"`
	Error         struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func newGUIBootstrapFailure(code, message string, exitCode int, cause error) error {
	return &guiBootstrapFailure{code: code, message: message, exitCode: exitCode, cause: cause}
}

func invalidGUIBootstrapArguments(cause error) error {
	return newGUIBootstrapFailure(guiBootstrapInvalidArgumentsCode, "GUI bootstrap 参数无效", 2, cause)
}

func classifyGUIBootstrapFailure(cause error) error {
	var existing *guiBootstrapFailure
	if errors.As(cause, &existing) {
		return existing
	}
	if code := productlayout.Diagnostic(cause); code != "" {
		return newGUIBootstrapFailure(code, "无法确认程序布局，请检查安装是否完整。", 15, cause)
	}
	switch {
	case errors.Is(cause, daemonctl.ErrInvalidIdentity):
		return newGUIBootstrapFailure(guiBootstrapInvalidIdentityCode, "GUI bootstrap 客户端身份无效", 10, cause)
	case errors.Is(cause, daemonctl.ErrDesktopUnsupported):
		return newGUIBootstrapFailure(guiBootstrapUnsupportedCode, "当前平台不支持 GUI bootstrap", 11, cause)
	case errors.Is(cause, daemonctl.ErrModeConflict):
		return newGUIBootstrapFailure(guiBootstrapModeConflictCode, "另一运行模式正在使用 daemon", 12, cause)
	case errors.Is(cause, daemonctl.ErrIncompatibleGeneration):
		return newGUIBootstrapFailure(guiBootstrapIncompatibleCode, "客户端与 daemon 构建不兼容", 13, cause)
	case daemonctl.IsReadinessUnconfirmed(cause):
		return newGUIBootstrapFailure(guiBootstrapUnconfirmedCode, "daemon 启动状态尚未确认", 14, cause)
	default:
		return newGUIBootstrapFailure(guiBootstrapFailedCode, "GUI bootstrap 失败", 15, cause)
	}
}

func unconfirmedGUIBootstrap(cause error) error {
	return newGUIBootstrapFailure(guiBootstrapUnconfirmedCode, "daemon 启动状态尚未确认", 14, cause)
}

func outputGUIBootstrapFailure(cause error) error {
	return newGUIBootstrapFailure(guiBootstrapOutputFailedCode, "GUI bootstrap 结果输出失败", 16, cause)
}

func isGUIBootstrapPath(args []string) bool {
	return len(args) >= 2 && args[0] == "gui" && (args[1] == "bootstrap" || args[1] == "restart")
}

func writeGUIBootstrapFailure(w io.Writer, bootstrapFailure *guiBootstrapFailure) error {
	var document guiBootstrapFailureDocument
	document.SchemaVersion = guiBootstrapSchemaVersion
	document.Error.Code = bootstrapFailure.code
	document.Error.Message = bootstrapFailure.message
	return writeGUIBootstrapDocument(w, document)
}

func writeGUIBootstrapDocument(w io.Writer, document any) error {
	encoded, marshalErr := json.Marshal(document)
	if marshalErr != nil {
		return marshalErr
	}
	encoded = append(encoded, '\n')
	if n, writeErr := w.Write(encoded); writeErr != nil {
		return writeErr
	} else if n != len(encoded) {
		return io.ErrShortWrite
	}
	return nil
}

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

type guiBootstrapper func(daemonctl.Identity, int) (daemonctl.DesktopBootstrapResult, error)

func defaultGUIBootstrap(identity daemonctl.Identity, ownerPID int) (daemonctl.DesktopBootstrapResult, error) {
	return daemonctl.BootstrapDesktop(identity, ownerPID)
}

func guiBootstrap(ctx context.Context, identity daemonctl.Identity, ownerPID int, output io.Writer, bootstrap guiBootstrapper) error {
	if ownerPID <= 0 {
		return invalidGUIBootstrapArguments(errCommandUsage)
	}
	result, err := bootstrap(identity, ownerPID)
	if err != nil {
		return classifyGUIBootstrapFailure(err)
	}
	desktop := result.Status.Mode == string(launchcontract.ModeDesktop) &&
		result.Status.DesktopOwnerPID != nil && *result.Status.DesktopOwnerPID == ownerPID
	service := result.Status.Mode == string(launchcontract.ModeSystemd) && result.Status.DesktopOwnerPID == nil
	if result.Status.ProductVersion != identity.ProductVersion || result.Status.BuildID != identity.BuildID ||
		(!desktop && !service) ||
		result.Status.PID <= 0 || result.Info.PID <= 0 || result.Status.PID != result.Info.PID {
		return unconfirmedGUIBootstrap(errors.New("GUI bootstrap authoritative confirmation failed"))
	}
	logging.Process(ctx).Debug("已确认 GUI 使用的后台", "event", "gui_daemon_confirmed", "owner_pid", ownerPID, "daemon_pid", result.Status.PID, "mode", result.Status.Mode, "log_level", result.Status.LogLevel)
	value := guiBootstrapSuccess{LogLevel: result.Status.LogLevel, SchemaVersion: guiBootstrapSchemaVersion, Endpoint: result.Info.Endpoint, Token: result.Info.Token, ProductVersion: identity.ProductVersion, BuildID: identity.BuildID, DaemonPID: result.Status.PID, Mode: result.Status.Mode}
	if err := writeGUIBootstrapDocument(output, value); err != nil {
		return outputGUIBootstrapFailure(err)
	}
	return nil
}

func newGUICommand(identity daemonctl.Identity, output io.Writer, bootstrap guiBootstrapper) *cobra.Command {
	if bootstrap == nil {
		bootstrap = defaultGUIBootstrap
	}
	gui := &cobra.Command{Use: "gui", Hidden: true, Args: cobra.NoArgs}
	gui.AddCommand(newGUIBootstrapCommand(identity, output, bootstrap), newGUILogDirectoryCommand(), newGUIRestartCommand(identity, output))
	return gui
}

func newGUIBootstrapCommand(identity daemonctl.Identity, output io.Writer, bootstrap guiBootstrapper) *cobra.Command {
	var ownerPID string
	var logLevel string
	var skipAutoLogin bool
	var systemdOnly bool
	bootstrapCommand := &cobra.Command{
		Use:    "bootstrap",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pid, err := strconv.Atoi(ownerPID)
			if err != nil || pid <= 0 {
				return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
			}
			selected := bootstrap
			if systemdOnly {
				if logLevel != "" || skipAutoLogin {
					return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
				}
				selected = daemonctl.BootstrapManagedDesktop
			} else if logLevel != "" || skipAutoLogin {
				if logLevel == "" {
					logLevel = "debug"
				}
				if logLevel != "info" && logLevel != "debug" && logLevel != "trace" {
					return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
				}
				selected = func(id daemonctl.Identity, owner int) (daemonctl.DesktopBootstrapResult, error) {
					return daemonctl.BootstrapDesktopWithLogLevel(id, owner, logLevel, skipAutoLogin)
				}
			}
			return wrapCommandOperation(guiBootstrap(cmd.Context(), identity, pid, output, selected))
		},
	}
	bootstrapCommand.Flags().StringVar(&ownerPID, "owner-pid", "", "")
	bootstrapCommand.MarkFlagRequired("owner-pid")
	bootstrapCommand.Flags().StringVar(&logLevel, "log-level", "", "")
	bootstrapCommand.Flags().BoolVar(&skipAutoLogin, "skip-auto-login", false, "")
	bootstrapCommand.Flags().BoolVar(&systemdOnly, "systemd-only", false, "")
	return bootstrapCommand
}
