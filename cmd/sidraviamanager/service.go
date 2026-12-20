package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"runtime"
	"slices"

	"sidravia"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/logging"
	"sidravia/internal/background/management"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/installation/userservice"
)

func runService(ctx context.Context, args []string, out io.Writer) int {
	response := servicecommand.Response{Version: 1}
	logger := logging.Process(ctx)
	var operation string
	write := func(code string, exit int) int {
		response.Code = code
		response.OK = exit == 0
		if operation != "" {
			if response.OK {
				logger.Info("后台服务操作已完成", "event", "service_operation_finished", "operation", operation, "running", response.State.Running, "daemon_pid", response.DaemonPID)
			} else {
				logger.Warn("后台服务操作未完成", "event", "service_operation_failed", "operation", operation, "reason_code", code, "running", response.State.Running, "recovery_pending", response.State.RecoveryPending, "recovery_blocked", response.State.RecoveryBlocked)
			}
		}
		if err := json.NewEncoder(out).Encode(response); err != nil {
			return 1
		}
		return exit
	}
	if len(args) == 0 {
		return write("invalid_arguments", 2)
	}
	if runtime.GOOS != "linux" && !slices.Contains(servicecommand.Actions(), args[0]) {
		return write("unsupported", 1)
	}
	request := servicecommand.Request{Action: args[0]}
	flags := flag.NewFlagSet(request.Action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var discardConfirmed bool
	switch request.Action {
	case "release":
		flags.IntVar(&request.OwnerPID, "owner-pid", 0, "desktop owner")
		fallthrough
	case "takeover":
		flags.BoolVar(&request.InterruptSession, "interrupt-session", false, "allow one-shot interruption")
	case "restart":
		flags.StringVar(&request.LogLevel, "log-level", "", "info, debug or trace")
	case "discard", "discard-damaged":
		flags.BoolVar(&discardConfirmed, "yes", false, "confirm discard")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 ||
		((request.Action == "discard" || request.Action == "discard-damaged") && !discardConfirmed) {
		return write("invalid_arguments", 2)
	}
	switch request.Action {
	case "restart", "register", "unregister", "takeover", "release", "recover", "discard", "discard-damaged",
		"replace", "start", "stop", "enable", "disable", "linger-on", "linger-off":
		operation = request.Action
		logger.Info("开始后台服务操作", "event", "service_operation_started", "operation", operation)
	}
	identity, err := daemonctl.NewIdentity(sidravia.ProductVersion, BuildID)
	if err != nil {
		return write("invalid_client_identity", 1)
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		if code := layout.Diagnostic(err); code != "" {
			return write(code, 1)
		}
		return write("installation_busy", 1)
	}
	defer release()
	result, err := management.RunService(ctx, identity, request)
	response.State = result.State
	if err == nil {
		response.DaemonPID = serviceReceiptPID(request.Action, result)
	}
	if code := layout.Diagnostic(err); code != "" {
		return write(code, 1)
	}
	switch {
	case err == nil:
		return write("ok", 0)
	case errors.Is(err, errors.ErrUnsupported):
		return write("unsupported", 1)
	case runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission):
		return write("service_access_denied", 1)
	case errors.Is(err, servicecommand.ErrInvalidRequest):
		return write("invalid_arguments", 2)
	case errors.Is(err, userservice.ErrServiceJournalDamaged):
		return write("service_journal_damaged", 1)
	case errors.Is(err, userservice.ErrServiceJournal) && !errors.Is(err, userservice.ErrServiceRecovery):
		return write("service_journal_unreadable", 1)
	case errors.Is(err, userservice.ErrServiceRecovery):
		return write("service_recovery_required", 1)
	case errors.Is(err, userservice.ErrServiceStop):
		return write("service_stop_unconfirmed", 1)
	case errors.Is(err, userservice.ErrServiceConflict), errors.Is(err, daemonctl.ErrModeConflict):
		return write("service_conflict", 1)
	case errors.Is(err, userservice.ErrServiceLogLevel):
		return write("service_log_level_unconfirmed", 1)
	case errors.Is(err, userservice.ErrServiceUnavailable):
		return write("service_unavailable", 1)
	default:
		return write("service_operation_failed", 1)
	}
}

func serviceReceiptPID(action string, result management.ServiceResult) int {
	if pid := result.Confirmed.Info.PID; pid > 0 {
		return pid
	}
	// Both platform start operations have already checked MainPID against IPC.
	if result.State.Running && (action == "start" || runtime.GOOS == "windows") {
		return result.State.MainPID
	}
	return 0
}
