package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"time"

	"sidravia"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
)

// runPipeStream is a private GUI child. Neither endpoint nor credentials
// come from arguments. Only IPC frames may appear on stdout.
func runPipeStream(action, expected string) int {
	release, err := startgate.AcquireRun()
	if err != nil {
		return 20
	}
	defer release()
	for _, file := range []*os.File{os.Stdin, os.Stdout} {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return 2
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var stream net.Conn
	switch action {
	case "user-stream":
		stream, err = daemonctl.OpenApplicationStream(ctx, daemonctl.Identity{BuildID: BuildID, ProductVersion: sidravia.ProductVersion}, expected)
		if err != nil {
			return 15
		}
	case "service-stream":
		ns, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
		if err != nil || !ns.IsProduction() {
			return 2
		}
		executable, err := os.Executable()
		if err != nil {
			return 1
		}
		facts, err := layout.Inspect(filepath.Dir(executable))
		if err != nil || facts.DataMode != layout.ModeInstalled || facts.Package != "msi" || facts.CommandOwner != "system" {
			return 19
		}
		var peer winservice.Peer
		stream, peer, err = winservice.DialStream(ctx, BuildID, sidravia.ProductVersion)
		if err != nil {
			return 15
		}
		if daemonctl.ServiceGenerationID(peer.Generation) != expected {
			_ = stream.Close()
			return 13
		}
	default:
		return 2
	}
	cancel()
	if err := relayServiceStream(os.Stdin, os.Stdout, stream); err != nil {
		return 1
	}
	return 0
}
