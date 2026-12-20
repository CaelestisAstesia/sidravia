package transport

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestClientRejectsUnprovenPeerBeforeSendingProof(t *testing.T) {
	rawClient, rawPeer := net.Pipe()
	client, peer := Stream(rawClient), Stream(rawPeer)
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

func TestGenerationHandsOffRawStreamWithoutHelloDeadline(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := AcceptGeneration(ctx, peer, "private", "build")
		if err == nil {
			defer c.Close()
			frame, e := c.Read(ctx, 1)
			err = e
			if e == nil {
				err = c.Write(ctx, frame)
			}
		}
		done <- err
	}()
	if err := VerifyGeneration(ctx, client, "private", "build"); err != nil {
		t.Fatal(err)
	}
	// The relay performs raw reads and writes after an idle period.
	time.Sleep(helloTimeout + 100*time.Millisecond)
	frame := []byte{0, 0, 0, 1, 42}
	if _, err := client.Write(frame); err != nil {
		t.Fatal(err)
	}
	var got [5]byte
	if _, err := io.ReadFull(client, got[:]); err != nil || !bytes.Equal(frame, got[:]) {
		t.Fatalf("reply=%v err=%v", got, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
