//go:build (!linux && !windows) || android

package daemonctl

import (
	"context"

	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
)

func localRuntimeInfo(_ string, info contract.RuntimeInfo) (contract.RuntimeInfo, error) {
	return info, nil
}

func connectIPC(ctx context.Context, info contract.RuntimeInfo, identity Identity) (Client, error) {
	return client.Connect(ctx, info.Endpoint, info.Token, identity.BuildID)
}
