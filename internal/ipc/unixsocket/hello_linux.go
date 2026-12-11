//go:build linux && !android

package unixsocket

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"sidravia/internal/ipc/transport"
)

const (
	helloPrefix  = "sidravia-unix-v1\n"
	helloOK      = helloPrefix + "ok"
	helloLimit   = 512
	helloTimeout = time.Second
)

// CandidateEnabled opts an isolated Linux candidate into the native endpoint.
// Until that endpoint is accepted, ordinary installations keep WebSocket.
func CandidateEnabled() bool {
	return os.Getenv("SIDRAVIA_INTERNAL_UNIX_IPC") == "1"
}

// Connect authenticates the exact runtime generation before returning an IPC
// message connection. The accepted socket is the one used through the session.
func Connect(ctx context.Context, path, token, buildID string) (transport.Connection, error) {
	raw, err := Dial(ctx, path)
	if err != nil {
		return nil, err
	}
	connection := transport.Stream(raw)
	if err := clientHello(ctx, connection, token, buildID); err != nil {
		return nil, errors.Join(err, connection.Close())
	}
	return connection, nil
}

func clientHello(ctx context.Context, conn transport.Connection, token, buildID string) error {
	message, err := helloMessage(token, buildID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	if err := conn.Write(ctx, message); err != nil {
		return fmt.Errorf("unix socket: write generation handshake: %w", err)
	}
	data, err := conn.Read(ctx, int64(len(helloOK)))
	if err != nil {
		return fmt.Errorf("unix socket: read generation handshake: %w", err)
	}
	if !bytes.Equal(data, []byte(helloOK)) {
		return errors.New("unix socket: invalid generation acknowledgement")
	}
	return nil
}

// AcceptGeneration takes a caller-verified local connection and authenticates
// the private generation token and current build before returning a stream.
// Ownership of raw transfers here even if the handshake is rejected.
func AcceptGeneration(ctx context.Context, raw net.Conn, token, buildID string) (transport.Connection, error) {
	conn := transport.Stream(raw)
	if err := serverHello(ctx, conn, token, buildID); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func serverHello(ctx context.Context, conn transport.Connection, token, buildID string) error {
	expected, err := helloMessage(token, buildID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	data, err := conn.Read(ctx, helloLimit)
	if err != nil {
		return fmt.Errorf("unix socket: read generation handshake: %w", err)
	}
	if subtle.ConstantTimeCompare(data, expected) != 1 {
		return errors.New("unix socket: generation authentication failed")
	}
	if err := conn.Write(ctx, []byte(helloOK)); err != nil {
		return fmt.Errorf("unix socket: acknowledge generation: %w", err)
	}
	return nil
}

func helloMessage(token, buildID string) ([]byte, error) {
	if token == "" || buildID == "" || len(helloPrefix)+len(buildID)+1+len(token) > helloLimit {
		return nil, errors.New("unix socket: invalid generation identity")
	}
	return []byte(helloPrefix + buildID + "\n" + token), nil
}
