package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestStreamMessagesAndReadLimit(t *testing.T) {
	rawClient, rawServer := net.Pipe()
	client := Stream(rawClient)
	server := Stream(rawServer)
	t.Cleanup(func() { _ = client.Close() })
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	written := make(chan error, 1)
	go func() {
		for _, message := range [][]byte{nil, []byte("status")} {
			if err := client.Write(ctx, message); err != nil {
				written <- err
				return
			}
		}
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], 1<<30)
		_, err := rawClient.Write(header[:])
		written <- err
	}()
	for _, want := range [][]byte{nil, []byte("status")} {
		got, err := server.Read(ctx, 6)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("Read() = %q, %v, want %q", got, err, want)
		}
	}
	if _, err := server.Read(ctx, 6); err == nil || ctx.Err() != nil {
		t.Fatalf("oversized header result = %v, context = %v", err, ctx.Err())
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
}

func TestStreamCanceledReadDoesNotPoisonNextDeadline(t *testing.T) {
	rawClient, rawServer := net.Pipe()
	client := Stream(rawClient)
	server := Stream(rawServer)
	t.Cleanup(func() { _ = client.Close() })
	t.Cleanup(func() { _ = server.Close() })
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	pending, cancel := context.WithCancel(ctx)
	defer cancel()
	read := make(chan error, 1)
	go func() {
		_, err := server.Read(pending, 8)
		read <- err
	}()
	cancel()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("canceled read succeeded")
		}
	case <-ctx.Done():
		t.Fatal("canceled read did not return")
	}

	written := make(chan error, 1)
	go func() { written <- client.Write(ctx, []byte("new")) }()
	message, err := server.Read(ctx, 8)
	if err != nil || string(message) != "new" {
		t.Fatalf("next read = %q, %v", message, err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
}
