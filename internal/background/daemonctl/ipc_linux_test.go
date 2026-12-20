//go:build linux && !android

package daemonctl

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sidravia/internal/ipc/unixsocket"
)

func TestLinuxTransportSelection(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "sdrv-session-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	record := filepath.Join(root, "runtime.json")
	published := runtime(os.Getpid())
	t.Setenv("FLATPAK_ID", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got, err := localRuntimeInfo(record, published); err != nil || !strings.HasPrefix(got.Endpoint, "unix:///") {
		t.Fatalf("headless Unix endpoint: %v", err)
	}

	if _, err := connectIPC(t.Context(), published, testIdentity(t)); err == nil || !strings.Contains(err.Error(), "Unix socket") {
		t.Fatalf("accepted web endpoint: %v", err)
	}
	t.Setenv("FLATPAK_ID", "io.test.Sidravia")
	if _, err := localRuntimeInfo(record, published); err == nil {
		t.Fatal("accepted sandbox without runtime directory")
	}

	t.Setenv("FLATPAK_ID", "")
	longDir := filepath.Join(root, strings.Repeat("a", 100))
	if err := os.Mkdir(longDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"relative", longDir} {
		t.Setenv("XDG_RUNTIME_DIR", invalid)
		if _, err := localRuntimeInfo(record, published); err == nil {
			t.Fatal("invalid session fell back to WebSocket")
		}
	}

	t.Setenv("XDG_RUNTIME_DIR", root)
	if err := os.Mkdir(filepath.Join(root, "sidravia"), 0o700); err != nil {
		t.Fatal(err)
	}
	local, err := localRuntimeInfo(record, published)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(local.Endpoint)
	if err != nil || endpoint.Scheme != "unix" {
		t.Fatalf("expected default Unix endpoint: %v", err)
	}
	if _, err := connectIPC(context.Background(), local, testIdentity(t)); !errors.Is(err, unixsocket.ErrEndpointMissing) {
		t.Fatalf("missing socket: %v", err)
	}
}
