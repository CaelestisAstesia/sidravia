package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"

	"sidravia/internal/background/logging"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/update"
	"sidravia/internal/update/invocation"
)

var ProductVersion = "0.5.0-alpha.1"
var BuildID = "dev"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	args := os.Args[1:]
	readOnly := invocation.ReadOnly(args)
	if invocation.Worker(args) {
		// The parent already redirected the worker to its private retained log.
		ctx = logging.WithProcessLogger(ctx, os.Stderr, "msi_worker")
	} else if !readOnly {
		ctx = logging.OpenCommand(ctx, os.Stderr, "updater")
	}
	release := func() {}
	if !readOnly {
		lease, err := startgate.AcquireRun()
		if err != nil {
			logging.Process(ctx).Warn("维护期间更新命令未启动", "event", "update_admission_failed", "phase", "admission", "reason_code", "maintenance_active")
			json.NewEncoder(os.Stdout).Encode(map[string]any{"schemaVersion": 1, "ok": false, "code": "maintenance_active", "message": "安装或更新正在进行，请稍后重试。"})
			cancel()
			os.Exit(1)
		}
		release = lease
	}
	code := update.Run(ctx, args, ProductVersion, BuildID, os.Stdout)
	release()
	cancel()
	os.Exit(code)
}
