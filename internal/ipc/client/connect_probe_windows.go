//go:build sidravia_scm_pipe_probe

package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
)

const ProbeReadOnlyHTTPHeader = "public-read-only-fixture"

func ConnectReadOnlyPipeProbe(ctx context.Context, conn net.Conn, buildID string) (*Client, error) {
	const authority = "sidravia-test.invalid"
	var used atomic.Bool
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if network != "tcp" || addr != authority+":80" || used.Swap(true) {
				return nil, errors.New("invalid or repeated dial of verified pipe")
			}
			return conn, nil
		},
	}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirect disabled for verified pipe")
		},
	}
	return connectHTTP(ctx, "ws://"+authority+"/ipc", ProbeReadOnlyHTTPHeader, buildID, httpClient)
}
