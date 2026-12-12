//go:build linux && !android

package endpoint

import (
	"context"
	"fmt"
	"net"

	"sidravia/internal/ipc/transport"
	"sidravia/internal/ipc/unixsocket"
)

func listenLinuxCandidate(ctx context.Context, cfg Config) (*localHost, error) {
	if cfg.ServeLocal == nil || !unixsocket.CandidateEnabled() {
		return nil, nil
	}
	listener, err := unixsocket.Listen(cfg.RuntimeInfoPath)
	if err != nil {
		return nil, fmt.Errorf("host: listen native IPC: %w", err)
	}
	return startLocal(ctx, listener, func(ctx context.Context, raw net.Conn) (transport.Connection, error) {
		return unixsocket.AcceptGeneration(ctx, raw, cfg.Token, cfg.BuildID)
	}, cfg), nil
}
