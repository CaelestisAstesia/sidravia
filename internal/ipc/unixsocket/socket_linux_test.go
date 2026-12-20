//go:build linux && !android

package unixsocket

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSameUserRoundTripAndListenerGeneration(t *testing.T) {
	runtime := privateRuntime(t)
	record := filepath.Join(runtime, "runtime.json")
	first := listenTest(t, record)
	path := first.Addr().String()
	assertPrivatePath(t, path)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	accepted := make(chan net.Conn, 2)
	failed := make(chan error, 2)
	go func() {
		for range 2 {
			conn, err := first.Accept()
			if err != nil {
				failed <- err
				return
			}
			accepted <- conn
		}
	}()
	clash, err := Listen(record)
	if clash != nil {
		_ = clash.Close()
	}
	if !errors.Is(err, unix.EADDRINUSE) {
		t.Fatalf("second listener did not preserve the active address: %v", err)
	}
	client, err := dial(ctx, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var server net.Conn
	for range 2 {
		select {
		case server = <-accepted:
			defer server.Close()
		case err := <-failed:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	exchangeFixture(t, client, "", "client")
	exchangeFixture(t, server, "client", "server")
	exchangeFixture(t, client, "server", "")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, path)
	second := listenTest(t, record)
	if second.Addr().String() != path {
		t.Fatal("a new generation did not reuse the discovery address")
	}
	assertPrivatePath(t, path)
}

func TestStaleSocketAndUnexpectedNodes(t *testing.T) {
	runtime := privateRuntime(t)
	record := filepath.Join(runtime, "runtime.json")
	first := listenTest(t, record)
	path := first.Addr().String()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	second := listenTest(t, record)
	assertPrivatePath(t, path)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}

	untouched := filepath.Join(runtime, "existing")
	if err := os.WriteFile(untouched, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(untouched, path); err != nil {
		t.Fatal(err)
	}
	if l, err := Listen(record); err == nil {
		_ = l.Close()
		t.Fatal("listener replaced an unexpected pathname")
	}
	if resolved, err := os.Readlink(path); err != nil || resolved != untouched {
		t.Fatalf("unexpected node was altered: %q, %v", resolved, err)
	}
	if _, err := dial(context.Background(), path, 0); err == nil {
		t.Fatal("dial accepted a symlink")
	}
}

func TestRuntimeDirectoryRules(t *testing.T) {
	runtime := privateRuntime(t)
	record := filepath.Join(runtime, "runtime.json")
	flatpakRoot := filepath.Join(runtime, "app", "io.test.Sidravia")
	if err := os.MkdirAll(flatpakRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLATPAK_ID", "io.test.Sidravia")
	l := listenTest(t, record)
	if filepath.Dir(l.Addr().String()) != filepath.Join(flatpakRoot, "sidravia") {
		t.Fatalf("unexpected sandbox address %s", l.Addr())
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLATPAK_ID", "../outside")
	if l, err := Listen(record); err == nil {
		_ = l.Close()
		t.Fatal("listener accepted Flatpak path traversal")
	}
	t.Setenv("FLATPAK_ID", "")
	if err := os.Chmod(runtime, 0o750); err != nil {
		t.Fatal(err)
	}
	if l, err := Listen(record); err == nil {
		_ = l.Close()
		t.Fatal("listener accepted a shared runtime directory")
	}
}

// A compiled copy is also run twice as an isolated Flatpak command. Server and
// client are started using separate sandbox invocations of the same app ID.
func TestFlatpakSocket(t *testing.T) {
	role := os.Getenv("SIDRAVIA_SOCKET_FIXTURE")
	if role == "" {
		t.Skip("standalone sandbox fixture")
	}
	if os.Getenv("FLATPAK_ID") == "" {
		t.Fatal("fixture is not running as a Flatpak application")
	}
	dir, err := socketDirectory()
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "fixture-runtime.json")
	discovery := filepath.Join(dir, "fixture-address")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	switch role {
	case "server":
		server := listenTest(t, record)
		assertPrivatePath(t, server.Addr().String())
		if err := os.WriteFile(discovery, []byte(server.Addr().String()), 0o600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(discovery)
		server.(*listener).SetDeadline(time.Now().Add(5 * time.Second))
		conn, err := server.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		exchangeFixture(t, conn, "client", "server")
		if err := server.Close(); err != nil {
			t.Fatal(err)
		}
		assertMissing(t, server.Addr().String())
	case "client":
		path, err := waitDiscovery(ctx, discovery)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := dial(ctx, path, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		exchangeFixture(t, conn, "", "client")
		exchangeFixture(t, conn, "server", "")
	default:
		t.Fatal("unrecognized fixture role")
	}
}

func exchangeFixture(t *testing.T, conn net.Conn, receive, send string) {
	t.Helper()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if receive != "" {
		message := make([]byte, len(receive))
		if _, err := io.ReadFull(conn, message); err != nil || string(message) != receive {
			t.Fatalf("receive %q: %v", message, err)
		}
	}
	if send != "" {
		if _, err := io.WriteString(conn, send); err != nil {
			t.Fatal(err)
		}
	}
}

func waitDiscovery(ctx context.Context, path string) (string, error) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			return string(data), nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("wait for socket address: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func privateRuntime(t *testing.T) string {
	t.Helper()
	// Use a short pathname so test names do not consume the kernel's limit.
	runtime, err := os.MkdirTemp("/tmp", "sdrv-unix-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtime) })
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("FLATPAK_ID", "")
	return runtime
}

func listenTest(t *testing.T, record string) net.Listener {
	t.Helper()
	l, err := Listen(record)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func assertPrivatePath(t *testing.T, path string) {
	t.Helper()
	if err := checkOwnerMode(filepath.Dir(path), os.ModeDir|0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkOwnerMode(path, os.ModeSocket|0o600); err != nil {
		t.Fatal(err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing node at %s: %v", path, err)
	}
}

func TestPublishedSocketSurvivesLogin(t *testing.T) {
	root := privateRuntime(t)
	record := filepath.Join(root, "runtime.json")
	path, err := socketPath(temporaryDirectory(), record)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := PublishedPath(record, path); err != nil || got != path {
		t.Fatalf("changed after login: %s %v", got, err)
	}
	if _, err := PublishedPath(record+"-other", path); err == nil {
		t.Fatal("accepted another installation")
	}
	t.Setenv("FLATPAK_ID", "io.test.Sidravia")
	if _, err := PublishedPath(record, path); err == nil {
		t.Fatal("sandbox accepted temporary path")
	}
}
