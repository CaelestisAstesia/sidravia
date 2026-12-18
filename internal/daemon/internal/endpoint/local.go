//go:build linux || windows

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"sidravia/internal/ipc/transport"
)

// acceptPeer owns raw on entry. It closes rejected peers and transfers an
// authenticated connection to ServeLocal on success.
type acceptPeer func(context.Context, net.Conn) (transport.Connection, error)

type localHost struct {
	readiness sync.Once
	cancel    context.CancelFunc
	done      chan struct{}
	err       error // available once done is closed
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
