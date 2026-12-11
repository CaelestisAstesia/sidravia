//go:build !windows || !sidravia_scm_pipe_probe

package daemonctl

import "context"

func probePlatformService(context.Context, Identity) (ProbeResult, bool, error) {
	return ProbeResult{}, false, nil
}

func connectPlatformServiceForObservation(context.Context, Identity) (GenerationConnection, bool, error) {
	return GenerationConnection{}, false, nil
}
