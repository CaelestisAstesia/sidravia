//go:build linux && !android

package endpoint

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/transport"
	"sidravia/internal/ipc/unixsocket"
)

func TestLinuxLocalHost(t *testing.T) {
	cfg := validLinuxHostConfig(t)
	enableLinuxCandidate(t)
	path, err := unixsocket.Path(cfg.RuntimeInfoPath)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	cfg.OnReady = func() { close(ready) }
	exchange := make(chan error, 1)
	cfg.ServeLocal = func(ctx context.Context, conn transport.Connection) {
		defer conn.Close()
		data, err := conn.Read(ctx, 32)
		if err == nil {
			err = conn.Write(ctx, data)
		}
		exchange <- err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, cfg) }()
	select {
	case <-ready:
	case err := <-stopped:
		t.Fatalf("endpoint failed before readiness: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	data, err := os.ReadFile(cfg.RuntimeInfoPath)
	if err != nil {
		t.Fatal(err)
	}
	info, err := contract.DecodeRuntimeInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	web, err := url.Parse(info.Endpoint)
	if err != nil || web.Scheme != "ws" {
		t.Fatalf("public runtime record was not kept in the existing form: %v", err)
	}
	for _, identity := range []struct{ token, build string }{
		{cfg.Token + "stale", cfg.BuildID},
		{cfg.Token, cfg.BuildID + "-mismatch"},
	} {
		conn, err := unixsocket.Connect(ctx, path, identity.token, identity.build, info.PID)
		if err == nil {
			_ = conn.Close()
			t.Fatal("stale identity reached the Unix connection")
		}
	}
	select {
	case err := <-exchange:
		t.Fatalf("unauthenticated connection reached the IPC callback: %v", err)
	default:
	}
	conn, err := unixsocket.Connect(ctx, path, info.Token, info.BuildID, info.PID)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Write(ctx, []byte("test")); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.Read(ctx, 32)
	if err != nil || string(reply) != "test" {
		t.Fatalf("native exchange = %q, %v", reply, err)
	}
	if err := <-exchange; err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("host did not stop")
	}
	for _, name := range []string{path, cfg.RuntimeInfoPath} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("resource was not removed: %v", err)
		}
	}
}

func TestLinuxLocalBindFailure(t *testing.T) {
	cfg := validLinuxHostConfig(t)
	runtime := enableLinuxCandidate(t)
	cfg.ServeLocal = func(context.Context, transport.Connection) {
		t.Error("failed native listener served a connection")
	}
	cfg.OnReady = func() { t.Error("failed native listener signalled readiness") }
	if err := os.Symlink(runtime, filepath.Join(runtime, "sidravia")); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), cfg); FailureStage(err) != "ipc_listen" {
		t.Fatalf("Run = %v, want IPC listen failure", err)
	}
	if _, err := os.Stat(cfg.RuntimeInfoPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("public runtime record survived the failure: %v", err)
	}
}

func enableLinuxCandidate(t *testing.T) string {
	t.Helper()
	runtime := t.TempDir()
	if err := os.Chmod(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("FLATPAK_ID", "")
	t.Setenv("SIDRAVIA_INTERNAL_UNIX_IPC", "1")
	return runtime
}
