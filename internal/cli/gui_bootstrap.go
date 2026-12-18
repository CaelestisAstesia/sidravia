package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"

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
	case errors.Is(cause, daemonctl.ErrDaemonStopped):
		return newGUIBootstrapFailure("daemon_stopped", "后台已停止", 18, cause)
	case errors.Is(cause, daemonctl.ErrInstallationMismatch):
		return newGUIBootstrapFailure("installation_mismatch", "运行中的后台来自另一安装目录", 19, cause)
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

type guiBootstrapper func(daemonctl.Identity, int) (daemonctl.DesktopBootstrapResult, error)

func defaultGUIBootstrap(identity daemonctl.Identity, ownerPID int) (daemonctl.DesktopBootstrapResult, error) {
	return daemonctl.OpenGUI(identity, ownerPID, "", false)
}

func guiBootstrap(ctx context.Context, identity daemonctl.Identity, ownerPID int, output io.Writer, bootstrap guiBootstrapper) error {
	if ownerPID <= 0 {
		return invalidGUIBootstrapArguments(errCommandUsage)
	}
	result, err := bootstrap(identity, ownerPID)
	if err != nil {
		return classifyGUIBootstrapFailure(err)
	}
	err = daemonctl.WriteDesktopReply(output, identity, ownerPID, result)
	if errors.Is(err, daemonctl.ErrInvalidDesktopReply) {
		return unconfirmedGUIBootstrap(err)
	}
	if err != nil {
		return outputGUIBootstrapFailure(err)
	}
	return nil
}

func newGUICommand(identity daemonctl.Identity, output io.Writer, bootstrap guiBootstrapper) *cobra.Command {
	if bootstrap == nil {
		bootstrap = defaultGUIBootstrap
	}
	gui := &cobra.Command{Use: "gui", Hidden: true, Args: cobra.NoArgs}
	gui.AddCommand(newOpenLocationCommand(), newGUIBootstrapCommand(identity, output, bootstrap), newGUILogDirectoryCommand(), newGUIRestartCommand(identity, output))
	return gui
}

func newGUIBootstrapCommand(identity daemonctl.Identity, output io.Writer, bootstrap guiBootstrapper) *cobra.Command {
	var ownerPID string
	var logLevel string
	var skipAutoLogin bool
	var systemdOnly, headlessOnly bool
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
			if systemdOnly || headlessOnly {
				if logLevel != "" || skipAutoLogin || systemdOnly && headlessOnly {
					return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
				}
				selected = daemonctl.BootstrapManagedDesktop
				if headlessOnly {
					selected = daemonctl.ConnectHeadlessForGUI
				}
			} else if logLevel != "" || skipAutoLogin {
				if logLevel == "" {
					logLevel = "debug"
				}
				if logLevel != "info" && logLevel != "debug" && logLevel != "trace" {
					return wrapCommandOperation(invalidGUIBootstrapArguments(errCommandUsage))
				}
				selected = func(id daemonctl.Identity, owner int) (daemonctl.DesktopBootstrapResult, error) {
					return daemonctl.OpenGUI(id, owner, logLevel, skipAutoLogin)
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
	bootstrapCommand.Flags().BoolVar(&headlessOnly, "headless-only", false, "")
	return bootstrapCommand
}
