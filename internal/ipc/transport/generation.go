package transport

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
	"strings"
	"time"
)

const (
	helloVersion = "sidravia-local-v2"
	helloOK      = helloVersion + "\nok"
	helloTimeout = time.Second
	nonceBytes   = 32
	nonceChars   = 2 * nonceBytes
	proofChars   = 2 * sha256.Size
)

// VerifyGeneration proves the private application generation on the same
// stream used for requests. The caller owns raw on both success and failure.
func VerifyGeneration(ctx context.Context, raw net.Conn, token, buildID string) error {
	if err := clientHello(ctx, Stream(raw), token, buildID); err != nil {
		return err
	}
	// A GUI relay uses raw I/O, without another Stream call to reset the deadline.
	return raw.SetDeadline(time.Time{})
}

func clientHello(ctx context.Context, conn Connection, token, buildID string) error {
	if token == "" || buildID == "" {
		return errors.New("local IPC: missing generation identity")
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()

	clientNonce, err := randomNonce()
	if err != nil {
		return err
	}
	if err := conn.Write(ctx, []byte(helloVersion+"\n"+clientNonce)); err != nil {
		return fmt.Errorf("local IPC: write generation challenge: %w", err)
	}
	frame, err := conn.Read(ctx, nonceChars+1+proofChars)
	if err != nil {
		return fmt.Errorf("local IPC: read server proof: %w", err)
	}
	serverNonce, proof, ok := strings.Cut(string(frame), "\n")
	if !ok || !validNonce(serverNonce) || !verifyProof(proof, token, "server", buildID, clientNonce, serverNonce) {
		return errors.New("local IPC: generation authentication failed")
	}
	if err := conn.Write(ctx, generationProof(token, "client", buildID, clientNonce, serverNonce)); err != nil {
		return fmt.Errorf("local IPC: write client proof: %w", err)
	}
	data, err := conn.Read(ctx, int64(len(helloOK)))
	if err != nil {
		return fmt.Errorf("local IPC: read generation acknowledgement: %w", err)
	}
	if !bytes.Equal(data, []byte(helloOK)) {
		return errors.New("local IPC: invalid generation acknowledgement")
	}
	return nil
}

// AcceptGeneration authenticates the same local connection in both directions
// with a challenge bound to the private generation token and current build.
// Ownership of raw transfers here even if the handshake is rejected.
func AcceptGeneration(ctx context.Context, raw net.Conn, token, buildID string) (Connection, error) {
	conn := Stream(raw)
	if err := serverHello(ctx, conn, token, buildID); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func serverHello(ctx context.Context, conn Connection, token, buildID string) error {
	if token == "" || buildID == "" {
		return errors.New("local IPC: missing generation identity")
	}
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()

	frame, err := conn.Read(ctx, int64(len(helloVersion)+1+nonceChars))
	if err != nil {
		return fmt.Errorf("local IPC: read generation challenge: %w", err)
	}
	clientNonce, ok := strings.CutPrefix(string(frame), helloVersion+"\n")
	if !ok || !validNonce(clientNonce) {
		return errors.New("local IPC: invalid generation challenge")
	}
	serverNonce, err := randomNonce()
	if err != nil {
		return err
	}
	proof := generationProof(token, "server", buildID, clientNonce, serverNonce)
	if err := conn.Write(ctx, append([]byte(serverNonce+"\n"), proof...)); err != nil {
		return fmt.Errorf("local IPC: write server proof: %w", err)
	}
	frame, err = conn.Read(ctx, proofChars)
	if err != nil {
		return fmt.Errorf("local IPC: read client proof: %w", err)
	}
	if !verifyProof(string(frame), token, "client", buildID, clientNonce, serverNonce) {
		return errors.New("local IPC: generation authentication failed")
	}
	if err := conn.Write(ctx, []byte(helloOK)); err != nil {
		return fmt.Errorf("local IPC: acknowledge generation: %w", err)
	}
	return nil
}

func randomNonce() (string, error) {
	var nonce [nonceBytes]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("local IPC: generate challenge: %w", err)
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
