//go:build !windows

package daemonctl

import "context"

func probeMachineStatus(context.Context, Identity) (ProbeResult, error) {
	return ProbeResult{}, ErrModeConflict
}
