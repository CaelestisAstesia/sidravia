//go:build linux && !android

// Package unixsocket provides the Linux pathname socket used by local IPC.
package unixsocket

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// ErrEndpointMissing reports that the socket disappeared from the verified
// parent directory, as expected after a normal daemon stop.
var ErrEndpointMissing = errors.New("unix socket: endpoint missing")

// Listen opens the socket for a runtime record. Its caller holds the record's
// singleton lease until the listener has closed.
func Listen(runtimeInfoPath string) (net.Listener, error) {
	path, err := Path(runtimeInfoPath)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("unix socket: create endpoint directory: %w", err)
	}
	if err := checkOwnerMode(dir, os.ModeDir|0o700); err != nil {
		return nil, fmt.Errorf("unix socket: inspect endpoint directory: %w", err)
	}
	if err := removeStale(path); err != nil {
		return nil, err
	}

	conn, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("unix socket: bind: %w", err)
	}
	// A restrictive parent already protects the endpoint while chmod adjusts
	// the socket mode. Do not change the process umask.
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, errors.Join(fmt.Errorf("unix socket: protect socket: %w", err), conn.Close())
	}
	node, err := os.Lstat(path)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("unix socket: identify bound socket: %w", err), conn.Close())
	}
	conn.SetUnlinkOnClose(false)
	return &listener{UnixListener: conn, path: path, node: node}, nil
}

// Path selects the local socket for the exact runtime record read by the
// caller. Redirected installation and systemd records use their own paths.
func Path(runtimeInfoPath string) (string, error) {
	if !absoluteClean(runtimeInfoPath) {
		return "", errors.New("unix socket: invalid runtime record path")
	}
	dir, err := socketDirectory()
	if err != nil {
		return "", err
	}
	return socketPath(dir, runtimeInfoPath)
}

func socketPath(dir, runtimeInfoPath string) (string, error) {
	key := sha256.Sum256([]byte(runtimeInfoPath))
	path := filepath.Join(dir, fmt.Sprintf("%x.sock", key[:12]))
	if len(path) >= len(unix.RawSockaddrUnix{}.Path) {
		return "", errors.New("unix socket: pathname exceeds the Linux limit")
	}
	return path, nil
}

// PublishedPath validates the address against the installation and local roots.
func PublishedPath(record, path string) (string, error) {
	if path == "" {
		return Path(record)
	}
	dir, err := endpointDirectory(path)
	if err != nil {
		return "", err
	}
	expected, err := socketPath(dir, record)
	if err != nil || expected != path || !absoluteClean(record) {
		return "", errors.New("unix socket: unexpected published path")
	}
	return path, nil
}

// dial verifies the UID and, when visible, the published process ID on the
// same connection that will carry the generation handshake.
func dial(ctx context.Context, path string, expectedPID int) (net.Conn, error) {
	dir, err := endpointDirectory(path)
	if err != nil {
		return nil, err
	}
	if !absoluteClean(path) || filepath.Dir(path) != dir {
		return nil, errors.New("unix socket: endpoint outside the runtime directory")
	}
	if err := checkOwnerMode(dir, os.ModeDir|0o700); err != nil {
		return nil, fmt.Errorf("unix socket: inspect endpoint directory: %w", err)
	}
	if err := checkOwnerMode(path, os.ModeSocket|0o600); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.Join(ErrEndpointMissing, err)
		}
		return nil, fmt.Errorf("unix socket: inspect peer socket: %w", err)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.Join(ErrEndpointMissing, err)
		}
		return nil, fmt.Errorf("unix socket: dial: %w", err)
	}
	if err := checkPeer(conn.(*net.UnixConn), expectedPID); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func temporaryDirectory() string { return fmt.Sprintf("/tmp/sidravia-%d", os.Geteuid()) }

// A daemon may predate the login session. Honor its published socket, never
// switch locations after a failed connection or leave a Flatpak sandbox.
func endpointDirectory(path string) (string, error) {
	if os.Getenv("FLATPAK_ID") == "" && filepath.Dir(path) == temporaryDirectory() {
		return temporaryDirectory(), nil
	}
	return socketDirectory()
}

func socketDirectory() (string, error) {
	root := os.Getenv("XDG_RUNTIME_DIR")
	if root == "" && os.Getenv("FLATPAK_ID") == "" {
		root = fmt.Sprintf("/run/user/%d", os.Geteuid())
		if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
			return temporaryDirectory(), nil
		}
	}
	if !absoluteClean(root) {
		return "", errors.New("unix socket: XDG_RUNTIME_DIR must be absolute and clean")
	}
	if appID := os.Getenv("FLATPAK_ID"); appID != "" {
		// Flatpak shares this application-owned path between invocations of
		// the same application without any host filesystem permission.
		if appID == "." || appID == ".." || strings.ContainsRune(appID, '/') {
			return "", errors.New("unix socket: invalid Flatpak application ID")
		}
		root = filepath.Join(root, "app", appID)
	}
	if err := checkOwnerMode(root, os.ModeDir|0o700); err != nil {
		return "", fmt.Errorf("unix socket: inspect XDG application runtime: %w", err)
	}
	return filepath.Join(root, "sidravia"), nil
}

func absoluteClean(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}

func checkOwnerMode(path string, mode os.FileMode) error {
	info, err := owned(path)
	if err != nil {
		return err
	}
	if info.Mode() != mode {
		return errors.New("unexpected path type or permissions")
	}
	return nil
}

func owned(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("unexpected path owner")
	}
	return info, nil
}

func removeStale(path string) error {
	node, err := owned(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("unix socket: inspect previous socket: %w", err)
	}
	// A previous process can die after bind and before chmod. This operation
	// runs inside the already-validated owner-only directory.
	if node.Mode().Type() != os.ModeSocket {
		return errors.New("unix socket: previous path is not a socket")
	}
	// Probe with the kernel, never delete just because a runtime record or PID
	// is missing. Do not block startup on a live socket's accept backlog.
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("unix socket: create stale probe: %w", err)
	}
	defer unix.Close(fd)
	err = unix.Connect(fd, &unix.SockaddrUnix{Name: path})
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil
	case errors.Is(err, unix.ECONNREFUSED):
		current, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unix socket: recheck previous socket: %w", err)
		}
		if !os.SameFile(node, current) {
			return errors.New("unix socket: previous path changed during probe")
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("unix socket: remove stale socket: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unix socket: previous socket is active or unavailable: %w", errors.Join(unix.EADDRINUSE, err))
	}
}

type listener struct {
	*net.UnixListener
	path      string
	node      os.FileInfo
	closeOnce sync.Once
	closeErr  error
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if err := checkPeer(conn, 0); err == nil {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func (l *listener) Close() error {
	l.closeOnce.Do(func() {
		l.closeErr = l.UnixListener.Close()
		current, err := os.Lstat(l.path)
		if err == nil && os.SameFile(current, l.node) {
			err = os.Remove(l.path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			l.closeErr = errors.Join(l.closeErr, fmt.Errorf("unix socket: clean up listener: %w", err))
		}
	})
	return l.closeErr
}

func checkPeer(conn *net.UnixConn, expectedPID int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("unix socket: access peer connection: %w", err)
	}
	var peer *unix.Ucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || peerErr != nil {
		return fmt.Errorf("unix socket: read peer credentials: %w", errors.Join(err, peerErr))
	}
	if peer.Uid != uint32(os.Geteuid()) {
		return errors.New("unix socket: peer UID differs from the current user")
	}
	// The peer PID can be masked across Flatpak PID namespaces. In that
	// case the generation proof still has to succeed on this socket.
	if expectedPID != 0 && peer.Pid != 0 && int(peer.Pid) != expectedPID {
		return errors.New("unix socket: peer PID differs from the runtime record")
	}
	return nil
}
