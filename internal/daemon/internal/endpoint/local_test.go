//go:build linux || windows

package endpoint

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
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
	ready := false
	host.signalReady(ctx, func() { ready = true })
	if !ready {
		t.Fatal("listener required a first connection to become ready")
	}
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

type drainingListener struct {
	failedListener
	closing chan struct{}
	release chan struct{}
}

func (l drainingListener) Close() error {
	close(l.closing)
	<-l.release
	return nil
}

func TestLocalHostAcceptFailurePrecludesReadinessBeforeDrain(t *testing.T) {
	listener := drainingListener{failedListener{acceptErr: errors.New("accept")}, make(chan struct{}), make(chan struct{})}
	host := startLocal(t.Context(), listener, nil, Config{})
	select {
	case <-listener.closing:
	case <-time.After(2 * time.Second):
		close(listener.release)
		t.Fatal("accept failure did not initiate shutdown")
	}
	host.signalReady(t.Context(), func() { t.Error("failed listener signalled readiness") })
	close(listener.release)
	if err := host.closeAndWait(); !errors.Is(err, listener.acceptErr) {
		t.Fatalf("lost accept failure: %v", err)
	}
}

type publishingStore struct {
	runtimeInfoTestReader
	duringCommit func()
}

func (s *publishingStore) Replace(_ context.Context, _ string, data []byte) error {
	s.data = data
	s.exists = true
	s.duringCommit()
	return nil
}

func TestPublishedHostRejectsFailureDuringPublication(t *testing.T) {
	for _, failure := range []string{"accept", "cancel"} {
		t.Run(failure, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			listen := func() net.Listener {
				l, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = l.Close() })
				return l
			}
			web, native := listen(), listen()
			cfg := Config{RuntimeInfoPath: filepath.Join(t.TempDir(), "runtime.json"), BuildID: "fixture", ProductVersion: "1.2.3", Token: strings.Repeat("a", 64), OnReady: func() { t.Error("signalled readiness during failed startup") }}
			host := startLocal(ctx, native, nil, cfg)
			store := &publishingStore{duringCommit: func() {
				if failure == "cancel" {
					cancel()
				} else {
					_ = native.Close()
				}
				select {
				case <-host.done:
				case <-time.After(time.Second):
					t.Error("native listener failed to drain")
				}
			}}
			err := servePublished(ctx, cfg, host, web, store, func(s *http.Server) error { return shutdownHTTPServer(s.Shutdown) })
			if !store.exists || failure == "accept" && !errors.Is(err, net.ErrClosed) || failure == "cancel" && err != nil {
				t.Fatalf("published=%t err=%v", store.exists, err)
			}
		})
	}
}
