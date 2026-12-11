//go:build linux && !android

package unixsocket

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"sidravia/internal/ipc/transport"
)

func TestClientRejectsUnprovenPeerBeforeSendingProof(t *testing.T) {
	rawClient, rawPeer := net.Pipe()
	client, peer := transport.Stream(rawClient), transport.Stream(rawPeer)
	t.Cleanup(func() { _ = client.Close() })
	t.Cleanup(func() { _ = peer.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const token = "private-runtime-token"
	result := make(chan error, 1)
	go func() {
		result <- clientHello(ctx, client, token, "fixture-build")
		_ = client.Close()
	}()
	challenge, err := peer.Read(ctx, int64(len(helloVersion)+1+nonceChars))
	nonce, ok := strings.CutPrefix(string(challenge), helloVersion+"\n")
	if err != nil || !ok || !validNonce(nonce) || bytes.Contains(challenge, []byte(token)) {
		t.Fatalf("unexpected client challenge shape (error %v)", err)
	}
	if err := peer.Write(ctx, []byte(strings.Repeat("1", nonceChars)+"\n"+strings.Repeat("0", proofChars))); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Fatal("unproven peer was admitted")
	}
	if data, err := peer.Read(ctx, proofChars); err == nil || len(data) != 0 {
		t.Fatalf("unproven peer received %d more bytes", len(data))
	}
}
