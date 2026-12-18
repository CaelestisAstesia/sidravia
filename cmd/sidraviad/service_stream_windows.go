package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
)

// runServiceStream is a private GUI child. Neither endpoint nor credentials
// come from arguments. Only IPC frames may appear on stdout.
func runServiceStream(expected string) int {
	ns, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil || !ns.IsProduction() {
		return 2
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		return 20
	}
	defer release()
	executable, err := os.Executable()
	if err != nil {
		return 1
	}
	facts, err := layout.Inspect(filepath.Dir(executable))
	if err != nil || facts.DataMode != layout.ModeInstalled || facts.Package != "msi" || facts.CommandOwner != "system" {
		return 19
	}
	for _, file := range []*os.File{os.Stdin, os.Stdout} {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return 2
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	stream, peer, err := winservice.DialStream(ctx, BuildID, ProductVersion)
	cancel()
	if err != nil {
		return 15
	}
	if daemonctl.ServiceGenerationID(peer.Generation) != expected {
		_ = stream.Close()
		return 13
	}
	if err := relayServiceStream(os.Stdin, os.Stdout, stream); err != nil {
		return 1
	}
	return 0
}
