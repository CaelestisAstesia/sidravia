package main

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestServiceRelay(t *testing.T) {
	for _, first := range []string{"gui", "service"} {
		t.Run(first, func(t *testing.T) {
			gui, input := net.Pipe()
			defer gui.Close()
			output, reader := net.Pipe()
			defer reader.Close()
			stream, service := net.Pipe()
			defer service.Close()
			deadline := time.Now().Add(3 * time.Second)
			for _, conn := range []net.Conn{gui, reader, service} {
				if err := conn.SetDeadline(deadline); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan error, 1)
			go func() { done <- relayServiceStream(input, output, stream) }()
			transfer := func(from, to net.Conn, payload string) {
				t.Helper()
				if _, err := io.WriteString(from, payload); err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, len(payload))
				if _, err := io.ReadFull(to, buf); err != nil || string(buf) != payload {
					t.Fatalf("relay bytes differ: %q / %v", buf, err)
				}
			}
			for range 2 {
				transfer(gui, service, "\x00\x00\x00\x02{}")
				transfer(service, reader, "\x00\x00\x00\x02[]")
			}
			if first == "gui" {
				gui.Close()
			} else {
				service.Close()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("opposite relay direction did not terminate")
			}
		})
	}
}
