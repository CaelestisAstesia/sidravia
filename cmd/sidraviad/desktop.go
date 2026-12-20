package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"

	"sidravia"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/installation/startgate"
)

// GUI helpers never take the serving process's instance lock.
func runDesktop(args []string) int {
	if len(args) == 2 && (args[0] == "service-stream" || args[0] == "user-stream") {
		return runPipeStream(args[0], args[1])
	}
	code, err := desktopRequest(args)
	if err == nil {
		return 0
	}
	return writeDesktopFailure(os.Stderr, code, err)
}

func writeDesktopFailure(out io.Writer, code string, err error) int {
	var restart *restartFailure
	switch {
	case errors.As(err, &restart):
		code = "service_restart_unconfirmed"
	case errors.Is(err, daemonctl.ErrMultiSession):
		code = "multi_session"
	case errors.Is(err, daemonctl.ErrDaemonStopped):
		code = "daemon_stopped"
	case errors.Is(err, daemonctl.ErrInstallationMismatch):
		code = "installation_mismatch"
	case errors.Is(err, daemonctl.ErrInvalidIdentity):
		code = "invalid_client_identity"
	case errors.Is(err, daemonctl.ErrModeConflict):
		code = "mode_conflict"
	case errors.Is(err, daemonctl.ErrIncompatibleGeneration):
		code = "incompatible_build"
	case daemonctl.IsReadinessUnconfirmed(err), errors.Is(err, daemonctl.ErrInvalidDesktopReply):
		code = "startup_unconfirmed"
	}
	if code == "" {
		code = "bootstrap_failed"
	}
	type failureDetail struct {
		status  int
		message string
	}
	failures := map[string]failureDetail{
		"invalid_arguments":       {2, "GUI bootstrap 参数无效"},
		"invalid_client_identity": {10, "GUI bootstrap 客户端身份无效"},
		"mode_conflict":           {12, "另一运行模式正在使用 daemon"},
		"incompatible_build":      {13, "客户端与 daemon 构建不兼容"},
		"startup_unconfirmed":     {14, "daemon 启动状态尚未确认"},
		"bootstrap_failed":        {15, "GUI bootstrap 失败"},
		"daemon_stopped":          {18, "后台已停止"},
		"installation_mismatch":   {19, "运行中的后台来自另一安装目录"},
		"maintenance_active":      {20, "安装维护正在进行"},
		"multi_session":           {21, "多 Session 后台正在运行，请通过 CTL 管理"},
	}
	if restart != nil {
		failures[code] = failureDetail{17, restart.Error()}
	}
	failure, ok := failures[code]
	if !ok {
		code = "bootstrap_failed"
		failure = failures[code]
	}
	_ = json.NewEncoder(out).Encode(map[string]any{"schemaVersion": 1, "error": map[string]string{"code": code, "message": failure.message}})
	return failure.status
}

func desktopRequest(args []string) (string, error) {
	invalid := errors.New("invalid desktop arguments")
	if len(args) == 0 || (args[0] != "bootstrap" && args[0] != "restart") {
		return "invalid_arguments", invalid
	}
	flags := flag.NewFlagSet("desktop", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	owner := flags.Int("owner-pid", 0, "")
	defaultLevel := ""
	if args[0] == "restart" {
		defaultLevel = "debug"
	}
	level := flags.String("log-level", defaultLevel, "")
	skip := flags.Bool("skip-auto-login", false, "")
	recovery := flags.String("msi-recovery-operation", "", "")
	service := flags.Bool("systemd-only", false, "")
	observe := flags.Bool("observe-only", false, "")
	external := flags.Bool("headless-only", false, "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *owner <= 0 || (*service && *external) || (*observe && (*service || *external || args[0] != "bootstrap")) {
		return "invalid_arguments", invalid
	}
	id, err := daemonctl.NewIdentity(sidravia.ProductVersion, BuildID)
	if err != nil {
		return "", err
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		return "maintenance_active", err
	}
	defer release()
	generation, err := daemonctl.VerifyDesktopOwner(*owner)
	if err != nil {
		return "", err
	}
	var result daemonctl.DesktopBootstrapResult
	switch {
	case *recovery != "":
		if !*skip || *observe || *service || *external || args[0] != "bootstrap" ||
			(*level != "" && *level != "debug" && *level != "trace" && *level != "info") {
			return "invalid_arguments", invalid
		}
		result, err = daemonctl.OpenGUIForMSIRecovery(id, *owner, *level, *recovery)
	case *observe:
		result, err = daemonctl.ObserveGUI(id, *owner, generation)
	case args[0] == "restart":
		if *service || *external || *skip || (*level != "debug" && *level != "trace" && *level != "info") {
			return "invalid_arguments", invalid
		}

		if _, checkErr := daemonctl.ObserveGUI(id, *owner, generation); checkErr != nil && !errors.Is(checkErr, daemonctl.ErrDaemonStopped) {
			return "", checkErr
		}
		registered, regErr := daemonctl.HasService()
		if regErr != nil {
			return "", regErr
		}
		if registered {
			result, err = manageDesktopService(id, *owner, "restart", *level)
			break
		}

		probe, err := daemonctl.Probe(id)
		if err != nil {
			return "", err
		}
		if probe.State != daemonctl.ProbeStopped {
			if probe.State != daemonctl.ProbeReachable || !daemonctl.MatchesDesktopOwner(probe.Status, *owner, generation) {
				return "", daemonctl.ErrModeConflict
			}
			if err := daemonctl.StopGeneration(context.Background(), id, probe.Info); err != nil {
				return "", err
			}
		}
		result, err = daemonctl.BootstrapDesktopWithLogLevel(id, *owner, *level, true)
		if err != nil {
			return "", err
		}
	case *service:
		result, err = daemonctl.BootstrapManagedDesktop(id, *owner)
	case *external:
		result, err = daemonctl.ConnectHeadlessForGUI(id, *owner)
	default:
		result, err = daemonctl.ObserveGUI(id, *owner, generation)
		if errors.Is(err, daemonctl.ErrDaemonStopped) {
			registered, regErr := daemonctl.HasService()
			if regErr != nil {
				return "", regErr
			}
			if registered {
				result, err = manageDesktopService(id, *owner, "start", "")
			} else {
				result, err = daemonctl.OpenGUI(id, *owner, *level, *skip)
			}
		}
	}
	if err != nil {
		return "", err
	}
	return "", daemonctl.WriteDesktopReply(os.Stdout, id, *owner, result)
}
