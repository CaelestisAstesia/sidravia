package daemonconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/terminal"
)

type Client = daemonctl.Client

type Connection struct {
	Acquire func(context.Context) (Client, error)
	Timeout time.Duration
}

// MayStart delegates all discovery, launch and
// readiness work to bootstrap. Auth owns only operation deadlines and cleanup.
func MayStart(identity daemonctl.Identity) Connection {
	return Connection{
		Acquire: func(ctx context.Context) (Client, error) {
			return daemonctl.AcquireHeadless(ctx, identity, "")
		},
		Timeout: 2 * time.Second,
	}
}

// ForObservation is the existing-daemon connection for read-only commands.
func ForObservation(identity daemonctl.Identity) Connection {
	return Connection{
		Acquire: func(ctx context.Context) (Client, error) {
			return daemonctl.ConnectExistingForObservation(ctx, identity)
		},
		Timeout: 2 * time.Second,
	}
}

func With(deps Connection, operation func(Client) error) error {
	connection, err := Connect(deps)
	if err != nil {
		if daemonctl.IsReadinessUnconfirmed(err) || errors.Is(err, daemonctl.ErrInstallationMismatch) {
			return err
		}
		return terminal.Failure("无法连接 sidraviad（请确认当前安装完整且 daemon 已启动）", err)
	}

	operationErr := operation(connection)
	closeErr := connection.Close()
	if operationErr != nil {
		if closeErr != nil {
			return fmt.Errorf("%w; %w", operationErr, terminal.Failure("清理 sidraviad 连接", closeErr))
		}
		return operationErr
	}
	// The operation succeeded; a connection cleanup failure must not turn a
	// successful result into a user-visible error.
	_ = closeErr
	return nil
}

func Connect(deps Connection) (Client, error) {
	acquired, err := deps.Acquire(context.Background())
	if err != nil {
		return nil, err
	}
	if acquired == nil {
		return nil, fmt.Errorf("无法连接 daemon（未找到运行中的 daemon）")
	}
	return acquired, nil
}

// CallQuery sends the canonical empty object for read-only queries.
// Its callers never acquire or start a new daemon generation.
func CallQuery(connection Client, timeout time.Duration, method string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return query(ctx, connection, method, json.RawMessage(`{}`))
}

func query(ctx context.Context, connection Client, method string, payload json.RawMessage) ([]byte, error) {
	response, err := connection.Call(ctx, method, payload)
	if err != nil {
		return nil, err
	}
	if !response.OK {
		code := ""
		if response.Error != nil {
			code = response.Error.Code
		}
		return nil, errors.New(terminal.IPCErrorText(code))
	}
	return response.Result, nil
}
