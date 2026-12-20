//go:build linux && !android

package unixsocket

import (
	"context"
	"errors"

	"sidravia/internal/ipc/transport"
)

// Connect authenticates the exact runtime generation before returning an IPC
// message connection. The accepted socket is the one used through the session.
func Connect(ctx context.Context, path, token, buildID string, expectedPID int) (transport.Connection, error) {
	if expectedPID <= 0 {
		return nil, errors.New("unix socket: missing generation PID")
	}
	raw, err := dial(ctx, path, expectedPID)
	if err != nil {
		return nil, err
	}
	if err := transport.VerifyGeneration(ctx, raw, token, buildID); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	return transport.Stream(raw), nil
}
