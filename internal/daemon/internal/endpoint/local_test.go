//go:build linux || windows

package endpoint

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"sidravia/internal/ipc/transport"
)

func TestLocalHostDrainsHandshakeAndSession(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first := make(chan struct{})
	serving := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var pending atomic.Bool
	host := startLocal(ctx, listener, func(ctx context.Context, raw net.Conn) (transport.Connection, error) {
		if pending.CompareAndSwap(false, true) {
			close(first)
			<-ctx.Done()
			return nil, errors.Join(ctx.Err(), raw.Close())
		}
		return transport.Stream(raw), nil
	}, Config{ServeLocal: func(ctx context.Context, conn transport.Connection) {
		defer conn.Close()
		close(serving)
		<-ctx.Done()
		close(cancelled)
		<-release
	}})
	for _, phase := range []chan struct{}{first, serving} {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		select {
		case <-phase:
		case <-ctx.Done():
			t.Fatal("one handshake blocked the listener")
		}
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("session not cancelled")
	}
	select {
	case <-host.done:
		t.Fatal("listener returned before session drained")
	default:
	}
	release <- struct{}{}
	select {
	case <-host.done:
		if err := host.closeAndWait(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("listener did not stop on cancellation")
	}
}

type failedListener struct{ acceptErr, closeErr error }

func (l failedListener) Accept() (net.Conn, error) { return nil, l.acceptErr }
func (l failedListener) Close() error              { return l.closeErr }
func (l failedListener) Addr() net.Addr            { return nil }

func TestLocalHostReportsAcceptAndCloseFailures(t *testing.T) {
	listener := failedListener{errors.New("accept"), errors.New("close")}
	host := startLocal(t.Context(), listener, nil, Config{})
	select {
	case <-host.done:
		if err := host.closeAndWait(); !errors.Is(err, listener.acceptErr) || !errors.Is(err, listener.closeErr) {
			t.Fatalf("listener error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("listener failure did not stop host")
	}
}
