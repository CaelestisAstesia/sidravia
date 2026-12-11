//go:build linux && !android

package unixsocket

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"sidravia/internal/ipc/transport"
)

const (
	helloVersion = "sidravia-unix-v2"
	helloOK      = helloVersion + "\nok"
	helloTimeout = time.Second
	nonceBytes   = 32
	nonceChars   = 2 * nonceBytes
	proofChars   = 2 * sha256.Size
)

// CandidateEnabled opts an isolated Linux candidate into the native endpoint.
// Until that endpoint is accepted, ordinary installations keep WebSocket.
func CandidateEnabled() bool {
	return os.Getenv("SIDRAVIA_INTERNAL_UNIX_IPC") == "1"
}

// Connect authenticates the exact runtime generation before returning an IPC
// message connection. The accepted socket is the one used through the session.
func Connect(ctx context.Context, path, token, buildID string, expectedPID int) (transport.Connection, error) {
	if expectedPID <= 0 {
		return nil, errors.New("unix socket: missing generation PID")
	}
	raw, err := dial(ctx, path, expectedPID)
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
	if token == "" || buildID == "" {
		return errors.New("unix socket: missing generation identity")
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()

	clientNonce, err := randomNonce()
	if err != nil {
		return err
	}
	if err := conn.Write(ctx, []byte(helloVersion+"\n"+clientNonce)); err != nil {
		return fmt.Errorf("unix socket: write generation challenge: %w", err)
	}
	frame, err := conn.Read(ctx, nonceChars+1+proofChars)
	if err != nil {
		return fmt.Errorf("unix socket: read server proof: %w", err)
	}
	serverNonce, proof, ok := strings.Cut(string(frame), "\n")
	if !ok || !validNonce(serverNonce) || !verifyProof(proof, token, "server", buildID, clientNonce, serverNonce) {
		return errors.New("unix socket: generation authentication failed")
	}
	if err := conn.Write(ctx, generationProof(token, "client", buildID, clientNonce, serverNonce)); err != nil {
		return fmt.Errorf("unix socket: write client proof: %w", err)
	}
	data, err := conn.Read(ctx, int64(len(helloOK)))
	if err != nil {
		return fmt.Errorf("unix socket: read generation acknowledgement: %w", err)
	}
	if !bytes.Equal(data, []byte(helloOK)) {
		return errors.New("unix socket: invalid generation acknowledgement")
	}
	return nil
}

// AcceptGeneration authenticates the same local connection in both directions
// with a challenge bound to the private generation token and current build.
// Ownership of raw transfers here even if the handshake is rejected.
func AcceptGeneration(ctx context.Context, raw net.Conn, token, buildID string) (transport.Connection, error) {
	conn := transport.Stream(raw)
	if err := serverHello(ctx, conn, token, buildID); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func serverHello(ctx context.Context, conn transport.Connection, token, buildID string) error {
	if token == "" || buildID == "" {
		return errors.New("unix socket: missing generation identity")
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()

	frame, err := conn.Read(ctx, int64(len(helloVersion)+1+nonceChars))
	if err != nil {
		return fmt.Errorf("unix socket: read generation challenge: %w", err)
	}
	clientNonce, ok := strings.CutPrefix(string(frame), helloVersion+"\n")
	if !ok || !validNonce(clientNonce) {
		return errors.New("unix socket: invalid generation challenge")
	}
	serverNonce, err := randomNonce()
	if err != nil {
		return err
	}
	proof := generationProof(token, "server", buildID, clientNonce, serverNonce)
	if err := conn.Write(ctx, append([]byte(serverNonce+"\n"), proof...)); err != nil {
		return fmt.Errorf("unix socket: write server proof: %w", err)
	}
	frame, err = conn.Read(ctx, proofChars)
	if err != nil {
		return fmt.Errorf("unix socket: read client proof: %w", err)
	}
	if !verifyProof(string(frame), token, "client", buildID, clientNonce, serverNonce) {
		return errors.New("unix socket: generation authentication failed")
	}
	if err := conn.Write(ctx, []byte(helloOK)); err != nil {
		return fmt.Errorf("unix socket: acknowledge generation: %w", err)
	}
	return nil
}

func randomNonce() (string, error) {
	var nonce [nonceBytes]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("unix socket: generate challenge: %w", err)
	}
	return hex.EncodeToString(nonce[:]), nil
}

func validNonce(nonce string) bool {
	if len(nonce) != nonceChars {
		return false
	}
	var data [nonceBytes]byte
	_, err := hex.Decode(data[:], []byte(nonce))
	return err == nil
}

func verifyProof(proof, token, role, buildID, clientNonce, serverNonce string) bool {
	return hmac.Equal([]byte(proof), generationProof(token, role, buildID, clientNonce, serverNonce))
}

func generationProof(token, role, buildID, clientNonce, serverNonce string) []byte {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(strings.Join([]string{helloVersion, role, buildID, clientNonce, serverNonce}, "\n")))
	proof := make([]byte, proofChars)
	hex.Encode(proof, mac.Sum(nil))
	return proof
}
