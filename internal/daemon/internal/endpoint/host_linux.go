//go:build linux

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"sidravia/internal/background/instancelock"
	"sidravia/internal/document/securefile"
)

// Run starts the daemon host on Linux. It validates its inputs, acquires a
// same-user single-instance flock for the whole host lifetime, listens only on
// 127.0.0.1 and optionally an owner-only Unix socket, publishes the runtime
// record through the secure store, and shuts down before releasing the lease.
func Run(ctx context.Context, cfg Config) error {
	return runLinuxHost(ctx, cfg, defaultLinuxHostDeps())
}

// linuxCandidateHost is the optional desktop Unix listener. Android shares
// this host's Linux build tag, but assembles its local endpoint separately.
type linuxCandidateHost struct {
	result       <-chan error
	closeAndWait func() error
}

// linuxHostDeps bundles the platform operations runLinuxHost depends on, so
// tests can inject private replacements for listener, store, signal or lock
// behavior. It is not an exported seam.
type linuxHostDeps struct {
	acquireLock func(runtimeInfoPath string) (int, error)
	releaseLock func(int) error
	newStore    func(securefile.SecureStoreOptions) (*securefile.SecureStore, error)
	listen      func(network, address string) (net.Listener, error)
	shutdown    func(server *http.Server) error
}

func defaultLinuxHostDeps() linuxHostDeps {
	return linuxHostDeps{
		acquireLock: acquireLinuxLock,
		releaseLock: func(fd int) error { return unix.Close(fd) },
		newStore:    securefile.NewSecureStore,
		listen:      net.Listen,
		shutdown: func(server *http.Server) error {
			return shutdownHTTPServer(server.Shutdown)
		},
	}
}

func runLinuxHost(ctx context.Context, cfg Config, deps linuxHostDeps) (result error) {
	if err := validateLinuxConfig(ctx, cfg); err != nil {
		return err
	}

	lockFD, err := deps.acquireLock(cfg.RuntimeInfoPath)
	if err != nil {
		return err
	}
	defer deps.releaseLock(lockFD)

	store, err := deps.newStore(securefile.SecureStoreOptions{
		IntendedOwnerSID:                   "",
		AllowUnsupportedProtectionFallback: cfg.AllowUnsupportedProtectionFallback,
		OnUnprotected:                      cfg.OnUnprotected,
		OnPostCommitDiagnostic:             cfg.OnPostCommitDiagnostic,
	})
	if err != nil {
		return fmt.Errorf("host: secure store: %w", err)
	}

	listener, err := deps.listen("tcp", "127.0.0.1:0")
	if err != nil {
		return &startupFailure{"ipc_listen", fmt.Errorf("host: listen: %w", err)}
	}
	defer listener.Close()

	hostCtx, cancelHost := context.WithCancel(ctx)
	defer cancelHost()
	local, err := listenLinuxCandidate(hostCtx, cfg)
	if err != nil {
		return &startupFailure{"ipc_listen", err}
	}
	var nativeError <-chan error
	if local != nil {
		nativeError = local.result
		defer func() { result = errors.Join(result, local.closeAndWait()) }()
	}

	info, err := publishRuntimeInfo(ctx, cfg, listener, store)
	if err != nil {
		return &startupFailure{"ipc_publish", err}
	}

	defer cleanupRuntimeInfo(cfg.RuntimeInfoPath, info, store, os.Remove)

	if cfg.OnReady != nil {
		cfg.OnReady()
	}

	server := &http.Server{Handler: cfg.Handler}
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- server.Serve(listener)
	}()

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case <-sigCtx.Done():
	case err := <-serverErr:
		if err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("host: server: %w", err)
		}
	case err := <-nativeError:
		if err != nil {
			return err
		}
	}
	cancelHost()

	if err := deps.shutdown(server); err != nil {
		return err
	}
	return nil
}

func validateLinuxConfig(ctx context.Context, cfg Config) error {
	if ctx == nil {
		return errors.New("host: nil context")
	}
	if cfg.RuntimeInfoPath == "" || !filepath.IsAbs(cfg.RuntimeInfoPath) || filepath.Clean(cfg.RuntimeInfoPath) != cfg.RuntimeInfoPath {
		return errors.New("host: runtime info path must be absolute and clean")
	}
	if cfg.Handler == nil {
		return errors.New("host: nil handler")
	}
	if cfg.Token == "" {
		return errors.New("host: empty token")
	}
	if cfg.ProductVersion == "" {
		return errors.New("host: empty product version")
	}
	if cfg.BuildID == "" {
		return errors.New("host: empty build ID")
	}
	return nil
}

// acquireLinuxLock creates the runtime directory with mode 0700, opens the lock
// file with O_CREAT|O_RDWR|O_CLOEXEC|O_NOFOLLOW and mode 0600, hardens it with
// Fchmod, and holds a nonblocking exclusive flock for the whole host lifetime.
// An already held lock returns a fixed "already running" error that does not
// include a path; other errors wrap and preserve their cause without printing
// token or handler data. The lock file remains as a harmless zero-length
// owner-only coordination inode after exit; it is never unlinked, so no inode
// replacement race is introduced.
func acquireLinuxLock(runtimeInfoPath string) (int, error) {
	lockPath := instancelock.RuntimeLockPath(runtimeInfoPath)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return -1, fmt.Errorf("host: create runtime directory: %w", err)
	}
	fd, err := unix.Open(lockPath, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return -1, fmt.Errorf("host: open lock: %w", err)
	}
	if err := unix.Fchmod(fd, 0o600); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("host: harden lock: %w", err)
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return -1, ErrAlreadyRunning
		}
		return -1, fmt.Errorf("host: acquire lock: %w", err)
	}
	return fd, nil
}
