//go:build !windows

package daemonctl

import "context"

func openMachine(context.Context, Identity) (GenerationConnection, ProbeResult, error) {
	return GenerationConnection{}, ProbeResult{}, ErrModeConflict
}
