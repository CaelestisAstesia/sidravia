package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/startgate"
)

func runLoginLaunch(args []string, out io.Writer) int {
	write := func(code string, exit int) int {
		result := shellintegration.Result{Version: 1, OK: exit == 0, Code: code, Capabilities: []string{}}
		if err := json.NewEncoder(out).Encode(result); err != nil {
			return 1
		}
		return exit
	}
	flags := flag.NewFlagSet("autostart launch", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	level := flags.String("log-level", "", "info, debug or trace")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 ||
		(*level != "info" && *level != "debug" && *level != "trace") {
		return write("invalid_arguments", 2)
	}
	identity, err := daemonctl.NewIdentity(ProductVersion, BuildID)
	if err != nil {
		return write("invalid_client_identity", 1)
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		return write("installation_busy", 1)
	}
	defer release()
	_, err = management.StartApplication(identity, *level)
	switch {
	case err == nil:
		return write("ok", 0)
	case errors.Is(err, daemonctl.ErrModeConflict):
		return write("service_conflict", 1)
	default:
		return write("autostart_launch_failed", 1)
	}
}
