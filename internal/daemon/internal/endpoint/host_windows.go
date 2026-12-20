//go:build windows

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/instancelock"
	"sidravia/internal/background/winservice"
	"sidravia/internal/document/securefile"
	"sidravia/internal/ipc/transport"
	"sidravia/internal/ipc/userpipe"
)

// Run starts the daemon host on Windows.
func Run(ctx context.Context, cfg Config) error {
	if cfg.WindowsService {
		return runService(ctx, cfg)
	}
	token := windows.GetCurrentProcessToken()
	defer token.Close()

	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return fmt.Errorf("host: get token user: %w", err)
	}
	sid := tokenUser.User.Sid.String()

	// Create a namespace-owned mutex for single-instance enforcement.
	mutexName := instancelock.RuntimeMutexName(sid, cfg.Namespace)
	mutexNameUTF16, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return fmt.Errorf("host: mutex name: %w", err)
	}
	mutex, err := windows.CreateMutex(nil, false, mutexNameUTF16)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		return ErrAlreadyRunning
	}
	if err != nil {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		return fmt.Errorf("host: create mutex: %w", err)
	}
	defer windows.CloseHandle(mutex)

	// Write runtime info.
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{
		IntendedOwnerSID:                   sid,
		AllowUnsupportedProtectionFallback: cfg.AllowUnsupportedProtectionFallback,
		OnUnprotected:                      cfg.OnUnprotected,
		OnPostCommitDiagnostic:             cfg.OnPostCommitDiagnostic,
	})
	if err != nil {
		return fmt.Errorf("host: secure store: %w", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return &startupFailure{"ipc_listen", fmt.Errorf("host: listen: %w", err)}
	}
	defer listener.Close()

	if cfg.ServeLocal == nil {
		return &startupFailure{"ipc_listen", errors.New("host: missing native handler")}
	}
	pipe, err := userpipe.Listen(sid, cfg.Token)
	if err != nil {
		return &startupFailure{"ipc_listen", fmt.Errorf("host: listen user pipe: %w", err)}
	}
	local := startLocal(ctx, pipe, func(ctx context.Context, raw net.Conn) (transport.Connection, error) {
		return transport.AcceptGeneration(ctx, raw, cfg.Token, cfg.BuildID)
	}, cfg)
	return servePublished(ctx, cfg, local, listener, store, func(server *http.Server) error { return shutdownHTTPServer(server.Shutdown) })
}

// Service startup requires the authorized pipe. Never publish a user runtime
// record or start the loopback server for a service, even on listen failure.
func runService(ctx context.Context, cfg Config) error {
	if cfg.ServeLocal == nil {
		return &startupFailure{"ipc_listen", errors.New("host: missing service handler")}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	listener, err := winservice.Listen(cfg.BuildID, cfg.ProductVersion, cfg.ServiceOperator)
	if err != nil {
		return &startupFailure{"ipc_listen", fmt.Errorf("host: listen service IPC: %w", err)}
	}
	host := startLocal(ctx, listener, listener.Authenticate, cfg)
	host.signalReady(ctx, cfg.OnReady)
	<-host.done
	return host.err
}
