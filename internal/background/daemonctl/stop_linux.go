//go:build linux && !android

package daemonctl

import (
	"errors"
	"syscall"

	"sidravia/internal/ipc/unixsocket"
)

func connectionRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, unixsocket.ErrEndpointMissing)
}
