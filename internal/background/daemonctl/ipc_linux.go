//go:build linux && !android

package daemonctl

import (
	"context"
	"errors"
	"net/url"

	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/unixsocket"
)

func localRuntimeInfo(path string, info contract.RuntimeInfo) (contract.RuntimeInfo, error) {
	if !unixsocket.CandidateEnabled() {
		return info, nil
	}
	path, err := unixsocket.Path(path)
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	endpoint := url.URL{Scheme: "unix", Path: path}
	info.Endpoint = endpoint.String()
	return info, nil
}

func connectIPC(ctx context.Context, info contract.RuntimeInfo, identity Identity) (Client, error) {
	if !unixsocket.CandidateEnabled() {
		return client.Connect(ctx, info.Endpoint, info.Token, identity.BuildID)
	}
	endpoint, err := url.Parse(info.Endpoint)
	if err != nil || endpoint.Scheme != "unix" || endpoint.Host != "" || endpoint.User != nil ||
		endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("unix candidate: endpoint must be a local Unix socket")
	}
	conn, err := unixsocket.Connect(ctx, endpoint.Path, info.Token, identity.BuildID, info.PID)
	if err != nil {
		return nil, err
	}
	return client.NewConnected(conn, identity.BuildID), nil
}
