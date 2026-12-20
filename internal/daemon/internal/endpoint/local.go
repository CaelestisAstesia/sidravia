//go:build linux || windows

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"sidravia/internal/document/securefile"
	"sidravia/internal/ipc/transport"
)

// acceptPeer owns raw on entry. It closes rejected peers and transfers an
// authenticated connection to ServeLocal on success.
type acceptPeer func(context.Context, net.Conn) (transport.Connection, error)

type localHost struct {
	unixSocket string
	readiness  sync.Once
	cancel     context.CancelFunc
	done       chan struct{}
	err        error // available once done is closed
}

func startLocal(ctx context.Context, listener net.Listener, authenticate acceptPeer, cfg Config) *localHost {
	ctx, cancel := context.WithCancel(ctx)
	host := &localHost{cancel: cancel, done: make(chan struct{})}
	closed := make(chan error, 1)
	context.AfterFunc(ctx, func() {
		closed <- listener.Close()
	})
	go func() {
		defer close(host.done)
		var clients sync.WaitGroup
		for {
			raw, err := listener.Accept()
			if err != nil {
				// An accept failure that wins the startup race rules out
				// readiness, even while Close or a peer is still draining.
				host.readiness.Do(func() {})
				if ctx.Err() == nil {
					host.err = fmt.Errorf("host: accept native IPC: %w", err)
				}
				break
			}
			clients.Go(func() {
				conn, err := authenticate(ctx, raw)
				if err == nil {
					cfg.ServeLocal(ctx, conn)
				}
			})
		}
		cancel()
		if err := <-closed; err != nil {
			host.err = errors.Join(host.err, fmt.Errorf("host: close native IPC: %w", err))
		}
		clients.Wait()
	}()
	return host
}

// signalReady competes with listener failure, without waiting for a client.
func (host *localHost) signalReady(ctx context.Context, ready func()) {
	host.readiness.Do(func() {
		if ready != nil && ctx.Err() == nil {
			ready()
		}
	})
}

func (host *localHost) closeAndWait() error {
	host.cancel()
	<-host.done
	return host.err
}

// servePublished keeps the old loopback record usable during migration. A
// native listener failure always participates in readiness and shutdown.
func servePublished(ctx context.Context, cfg Config, local *localHost, listener net.Listener, store securefile.Store, shutdown func(*http.Server) error) (result error) {
	var nativeDone <-chan struct{}
	var socket string
	if local != nil {
		nativeDone = local.done
		socket = local.unixSocket
		defer func() { result = errors.Join(result, local.closeAndWait()) }()
	}

	info, err := publishRuntimeInfo(ctx, cfg, listener, store, socket)
	if err != nil {
		return &startupFailure{"ipc_publish", err}
	}

	defer cleanupRuntimeInfo(cfg.RuntimeInfoPath, info, store, os.Remove)

	if local != nil {
		local.signalReady(ctx, cfg.OnReady)
	} else if cfg.OnReady != nil && ctx.Err() == nil {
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
	case <-nativeDone:
		// Deferred closeAndWait collects the listener failure after HTTP shutdown.
	}
	if local != nil {
		local.cancel()
	}

	if err := shutdown(server); err != nil {
		return err
	}
	return nil
}
