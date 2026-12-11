//go:build !windows && !linux && !darwin

package endpoint

import (
	"context"
	"errors"
)

// Run starts the daemon host. On non-Linux/non-Windows platforms it returns
// Unsupported.
func Run(ctx context.Context, cfg Config) error {
	return errors.New("sidraviad: unsupported platform; only Windows, Linux, and macOS are supported")
}
