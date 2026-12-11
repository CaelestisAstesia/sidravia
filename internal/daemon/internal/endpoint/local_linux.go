//go:build linux && !android

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"sidravia/internal/ipc/unixsocket"
)

type linuxLocalHost struct {
	listener net.Listener
	cancel   context.CancelFunc
	result   chan error
	done     chan struct{}
}

func listenLinuxCandidate(ctx context.Context, cfg Config) (*linuxCandidateHost, error) {
	if cfg.ServeLocal == nil || !unixsocket.CandidateEnabled() {
		return nil, nil
	}
	host, err := listenLinuxLocal(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &linuxCandidateHost{result: host.result, closeAndWait: host.closeAndWait}, nil
}

func listenLinuxLocal(ctx context.Context, cfg Config) (*linuxLocalHost, error) {
	listener, err := unixsocket.Listen(cfg.RuntimeInfoPath)
	if err != nil {
		return nil, fmt.Errorf("host: listen native IPC: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	host := &linuxLocalHost{
		listener: listener,
		cancel:   cancel,
		result:   make(chan error, 1),
		done:     make(chan struct{}),
	}
	go func() {
		defer close(host.done)
		host.result <- host.serve(ctx, cfg)
	}()
	return host, nil
}

func (host *linuxLocalHost) serve(ctx context.Context, cfg Config) error {
	var clients sync.WaitGroup
	defer func() {
		host.cancel()
		clients.Wait()
	}()
	for {
		raw, err := host.listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("host: accept native IPC: %w", err)
		}
		clients.Add(1)
		go func() {
			defer clients.Done()
			conn, err := unixsocket.AcceptGeneration(ctx, raw, cfg.Token, cfg.BuildID)
			if err != nil {
				return
			}
			cfg.ServeLocal(ctx, conn)
		}()
	}
}

func (host *linuxLocalHost) closeAndWait() error {
	host.cancel()
	err := host.listener.Close()
	<-host.done
	if err != nil {
		return fmt.Errorf("host: close native IPC: %w", err)
	}
	return nil
}
