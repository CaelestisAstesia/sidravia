// sidraviamanager handles current-user integration and background management.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"sidravia/internal/background/management"
	"sidravia/internal/installation/shellintegration"
)

var ProductVersion = "0.5.0-alpha.1"
var BuildID = "dev"

const usage = "sidraviamanager: status [--directory absolute-path | --layout] | path enable | path disable | autostart set gui | autostart set daemon | autostart disable\nLinux also supports service <action>, including restart --log-level LEVEL.\nResults: UTF-8 JSON version 1. Exit codes: 0 success, 1 operation failed, 2 invalid arguments.\nThis tool manages the current user’s integration and supported user services. Installation, upgrade, uninstall and data cleanup belong to the installer.\n"

func main() {
	ctx := context.Background()
	if runtime.GOOS != "linux" {
		os.Exit(runCommand(ctx, os.Args[1:]))
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	code := runCommand(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func runCommand(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "service" {
		return runService(ctx, args[1:], os.Stdout)
	}
	return run(args, os.Stdout, os.Executable, func(directory string, operation shellintegration.Operation, confirmation string) (shellintegration.Result, error) {
		return management.RunIntegration(ctx, directory, operation, confirmation)
	})
}

func run(args []string, out io.Writer, executable func() (string, error), execute func(string, shellintegration.Operation, string) (shellintegration.Result, error)) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help")) {
		if _, err := io.WriteString(out, usage); err != nil {
			return 1
		}
		return 0
	}
	queryDirectory := ""
	if len(args) == 3 && args[0] == "status" && args[1] == "--directory" && filepath.IsAbs(args[2]) && !strings.ContainsAny(args[2], "\x00\r\n\"") {
		queryDirectory = filepath.Clean(args[2])
		args = args[:1]
	}
	var operation shellintegration.Operation
	confirmation := ""
	if len(args) == 1 && args[0] == "status" {
		operation = shellintegration.Status
	} else if len(args) == 2 && args[0] == "status" && args[1] == "--layout" {
		operation = shellintegration.LayoutStatus
	} else if len(args) == 2 && args[0] == "path" && args[1] == "enable" {
		operation = shellintegration.EnablePath
	} else if len(args) == 2 && args[0] == "path" && args[1] == "disable" {
		operation = shellintegration.DisablePath
	} else if len(args) == 3 && args[0] == "path" && args[1] == "remove-unowned" && len(args[2]) == 64 {
		if _, err := hex.DecodeString(args[2]); err == nil {
			operation = shellintegration.RemoveUnownedPath
			confirmation = args[2]
		}
	} else if len(args) == 3 && args[0] == "msi" {
		switch args[1] {
		case "uninstall-integration":
			operation = shellintegration.RemoveMSIIntegration
		case "rollback-integration":
			operation = shellintegration.RestoreMSIIntegration
		}
		confirmation = args[2]
	} else if len(args) == 2 && args[0] == "autostart" && args[1] == "disable" {
		operation = shellintegration.DisableAutostart
	} else if len(args) == 3 && args[0] == "autostart" && args[1] == "set" && args[2] == "gui" {
		operation = shellintegration.StartGUI
	} else if len(args) == 3 && args[0] == "autostart" && args[1] == "set" && args[2] == "daemon" {
		operation = shellintegration.StartDaemon
	} else if len(args) == 2 && args[0] == "autostart" && args[1] == "reconcile" {
		operation = shellintegration.ReconcileAutostart
	}
	write := func(r shellintegration.Result, code int) int {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return 1
		}
		return code
	}
	if operation == "" {
		return write(shellintegration.Result{Version: 1, Code: "invalid_arguments", Capabilities: []string{}}, 2)
	}
	directory := queryDirectory
	if directory == "" {
		path, err := executable()
		if err != nil || !filepath.IsAbs(path) {
			return write(shellintegration.Result{Version: 1, Code: "executable_path_failed", Capabilities: []string{}}, 1)
		}
		directory = filepath.Dir(path)
	}
	r, err := execute(directory, operation, confirmation)
	if err != nil {
		r.OK = false
		r.Code = shellintegration.Code(err)
		return write(r, 1)
	}
	if !r.OK {
		return write(r, 1)
	}
	return write(r, 0)
}
