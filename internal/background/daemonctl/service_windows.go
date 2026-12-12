package daemonctl

import (
	"context"
	"errors"

	"sidravia/internal/background/winservice"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/transport"
)

func probeMachineStatus(ctx context.Context, identity Identity) (ProbeResult, error) {
	raw, peer, err := winservice.DialStream(ctx, identity.BuildID, identity.ProductVersion)
	if err != nil {
		return ProbeResult{}, wrapSafeOperation("连接 Windows 系统服务", err)
	}
	conn := client.NewConnected(transport.Stream(raw), identity.BuildID)
	result, err := inspectMachineStatus(ctx, conn, identity, int(peer.PID))
	if err := errors.Join(err, conn.Close()); err != nil {
		return ProbeResult{}, wrapSafeOperation("核对 Windows 系统服务状态", err)
	}
	return result, nil
}
