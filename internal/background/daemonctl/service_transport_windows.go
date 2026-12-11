//go:build sidravia_scm_pipe_probe

package daemonctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"time"

	"sidravia/internal/background/launch"
	"sidravia/internal/background/winservice"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
)

func probePlatformService(ctx context.Context, identity Identity) (ProbeResult, bool, error) {
	conn, publication, handled, err := openPlatformServiceProbe(ctx, identity)
	if !handled || err != nil {
		return ProbeResult{}, handled, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, err := inspectPlatformServiceProbe(ctx, conn, identity, publication)
	if err != nil {
		return ProbeResult{}, true, err
	}
	return ProbeResult{State: ProbeReachable, Status: status}, true, nil
}

func connectPlatformServiceForObservation(ctx context.Context, identity Identity) (GenerationConnection, bool, error) {
	conn, publication, handled, err := openPlatformServiceProbe(ctx, identity)
	if !handled || err != nil {
		return GenerationConnection{}, handled, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := inspectPlatformServiceProbe(ctx, conn, identity, publication); err != nil {
		return GenerationConnection{}, true, errors.Join(err, conn.Close())
	}
	return GenerationConnection{
		Client:     probeObservationClient{client: conn},
		Generation: sha256.Sum256([]byte(publication.Generation)),
	}, true, nil
}

func openPlatformServiceProbe(ctx context.Context, identity Identity) (*client.Client, winservice.ProbePublication, bool, error) {
	ns, err := productlayout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil || !ns.IsProduction() {
		return nil, winservice.ProbePublication{}, false, err
	}
	target, handled, err := winservice.FindReadOnlyPipe()
	if !handled || err != nil {
		return nil, winservice.ProbePublication{}, handled, err
	}
	if err := identity.validate(); err != nil {
		return nil, winservice.ProbePublication{}, true, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pipe, publication, err := target.Dial(ctx)
	if err != nil {
		return nil, winservice.ProbePublication{}, true, err
	}
	conn, err := client.ConnectReadOnlyPipeProbe(ctx, pipe, identity.BuildID)
	if err != nil {
		return nil, winservice.ProbePublication{}, true, errors.Join(err, pipe.Close())
	}
	return conn, publication, true, nil
}

func inspectPlatformServiceProbe(ctx context.Context, conn *client.Client, identity Identity, publication winservice.ProbePublication) (*contract.StatusResult, error) {
	response, err := conn.Call(ctx, contract.MethodDaemonStatus, nil)
	if err != nil || !response.OK {
		return nil, errors.Join(ErrConnectionUnavailable, err)
	}
	var status contract.StatusResult
	if err := json.Unmarshal(response.Result, &status); err != nil {
		return nil, err
	}
	if status.ProductVersion != identity.ProductVersion || status.BuildID != identity.BuildID {
		return nil, ErrIncompatibleGeneration
	}
	if status.PID != int(publication.PID) || status.Mode != contract.DaemonModeWindowsService || status.Status != "running" {
		return nil, ErrConnectionUnavailable
	}
	return &status, nil
}

type probeObservationClient struct{ client *client.Client }

func (c probeObservationClient) Call(ctx context.Context, method string, payload json.RawMessage) (contract.Response, error) {
	switch method {
	case contract.MethodDaemonStatus, contract.MethodDaemonIssues:
		return c.client.Call(ctx, method, payload)
	default:
		return contract.Response{}, errors.New("method disabled in read-only service transport probe")
	}
}

func (c probeObservationClient) Close() error { return c.client.Close() }

func (c probeObservationClient) SubscribeStateEvents(ctx context.Context) (contract.StateBootstrap, contract.StateEventStream, error) {
	return c.client.SubscribeStateEvents(ctx)
}
