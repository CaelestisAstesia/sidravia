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

	"sidravia"
	"sidravia/internal/background/logging"
	"sidravia/internal/background/management"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/update/query"
)

var BuildID = "dev"

const usage = "sidraviamanager: status [--directory absolute-path | --layout] | path enable | path disable | autostart set gui | autostart set daemon | autostart disable\nOn Windows, the machine MSI supports service status, start and stop for the designated operator.\nFrom the installed manager as an elevated administrator, preview service operator grant|revoke|automatic|manual for your own account with the service stopped. Only the designated operator may change startup. Grant installs the manual service if absent. Stop the application daemon first. Revoke removes the stopped manual service and retains its data. Verify operatorSID, productCode, productVersion and executable before repeating with --confirm TOKEN. Alternatively, service operator grant|revoke|automatic|manual --interactive asks for confirmation in Windows and returns only an exit code (3 if declined).\nLinux also supports service <action>, including restart --log-level LEVEL.\nResults: UTF-8 JSON version 1. Exit codes: 0 success, 1 operation failed, 2 invalid arguments.\nThis tool manages the current user’s integration and supported background services. Installation, upgrade and uninstall belong to the installer. Use cleanup status or cleanup apply --confirm TOKEN for installed user data.\n"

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
	if len(args) == 2 && args[0] == "update" && args[1] == "check" {
		if err := startgate.CheckRun(); err != nil {
			code, message := layout.Diagnostic(err), "无法确认当前程序布局。请检查安装是否完整。"
			if code == "" {
				code, message = "maintenance_active", "安装或更新正在进行，请稍后重试。"
			}
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
				"schemaVersion": 1, "ok": false, "code": code,
				"message": message,
			})
			return 1
		}

		return query.Run(ctx, nil, sidravia.ProductVersion, os.Stdout)
	}
	if len(args) > 0 && args[0] == "cleanup" {
		return runCleanup(ctx, args[1:], os.Stdout)
	}
	if len(args) == 6 && args[0] == "msi" {
		return checkMachinePackage(args[1], args[2], args[3], args[4], args[5])
	}
	if len(args) == 4 && args[0] == "msi" {
		switch args[1] {
		case "authorize-cleanup":
			return writeCleanup(os.Stdout, management.AuthorizeMSICleanup(ctx, args[2], args[3]), 1)
		case "cleanup-data":
			return writeCleanup(os.Stdout, management.CleanupRemovedMSI(ctx, args[2], args[3]), 1)
		default:
			return 2
		}
	}
	if len(args) >= 2 && args[0] == "service" && args[1] == "operator" {
		return runOperator(args[2:], os.Stdout)
	}
	if len(args) > 0 && args[0] != "status" && !(args[0] == "service" && len(args) > 1 && args[1] == "status") {
		ctx = logging.OpenCommand(ctx, os.Stderr, "manager")
	}
	if len(args) > 0 && args[0] == "service" {
		return runService(ctx, args[1:], os.Stdout)
	}
	return run(args, os.Stdout, os.Executable, func(directory string, operation shellintegration.Operation, confirmation string) (shellintegration.Result, error) {
		if operation == shellintegration.Status || operation == shellintegration.LayoutStatus {
			return management.RunIntegration(ctx, directory, operation, confirmation)
		}
		logger := logging.Process(ctx).With("operation", string(operation))
		logger.Info("开始修改系统集成", "event", "integration_operation_started")
		result, err := management.RunIntegration(ctx, directory, operation, confirmation)
		if err != nil || !result.OK {
			code := result.Code
			if err != nil {
				code = shellintegration.Code(err)
			}
			logger.Warn("系统集成操作失败", "event", "integration_operation_failed", "reason_code", code)
		} else {
			logger.Info("系统集成操作已完成", "event", "integration_operation_finished")
		}
		return result, err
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
	} else if len(args) == 3 && args[0] == "msi" && args[1] == "uninstall-system-task" {
		operation = shellintegration.RemoveSystemTask
		confirmation = args[2]
	} else if len(args) == 3 && args[0] == "msi" && args[1] == "uninstall-integration" {
		operation = shellintegration.RemoveMSIIntegration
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
