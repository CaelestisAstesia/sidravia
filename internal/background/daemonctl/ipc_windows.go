package daemonctl

import (
	"context"
	"net"

	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/transport"
	"sidravia/internal/ipc/userpipe"
)

func localRuntimeInfo(_ string, info contract.RuntimeInfo) (contract.RuntimeInfo, error) {
	info.Endpoint = "npipe:///" + userpipe.Generation(info.Token)
	return info, nil
}

func connectIPC(ctx context.Context, info contract.RuntimeInfo, identity Identity) (Client, error) {
	raw, err := userpipe.Dial(ctx, info.Token, identity.BuildID, info.PID)
	if err != nil {
		return nil, err
	}
	return client.NewConnected(transport.Stream(raw), identity.BuildID), nil
}

// OpenApplicationStream reopens the caller's own record, never a pipe path
// supplied by the GUI. A replacement daemon requires a new bootstrap.
func OpenApplicationStream(ctx context.Context, identity Identity, expected string) (net.Conn, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return nil, err
	}
	path, err := applicationRuntimePath(ns)
	if err != nil {
		return nil, err
	}
	info, err := ReadRuntimeInfo(path)
	if err != nil {
		return nil, err
	}
	if !matchesIdentity(identity, info) || userpipe.Generation(info.Token) != expected {
		return nil, ErrIncompatibleGeneration
	}
	if err := verifyApplicationInstallation(info.PID); err != nil {
		return nil, err
	}
	return userpipe.Dial(ctx, info.Token, identity.BuildID, info.PID)
}
