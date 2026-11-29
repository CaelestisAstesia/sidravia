package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"runtime"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/installation/userservice"
)

func runService(ctx context.Context, args []string, out io.Writer) int {
	response := servicecommand.Response{Version: 1}
	write := func(code string, exit int) int {
		response.Code = code
		response.OK = exit == 0
		if err := json.NewEncoder(out).Encode(response); err != nil {
			return 1
		}
		return exit
	}
	if len(args) == 0 {
		return write("invalid_arguments", 2)
	}
	if runtime.GOOS != "linux" {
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
	identity, err := daemonctl.NewIdentity(ProductVersion, BuildID)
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
	response.DaemonPID = result.Confirmed.Info.PID
	if code := layout.Diagnostic(err); code != "" {
		return write(code, 1)
	}
	switch {
	case err == nil:
		return write("ok", 0)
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
