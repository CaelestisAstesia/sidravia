//go:build linux

package environment

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestLogindResumeSignalsRequireTrustedOwnerAndExactShape(t *testing.T) {
	handler := &logindResumeSignals{changed: make(chan struct{}, 1), failed: make(chan error, 1)}
	owner := ":1.12"
	handler.owner.Store(&owner)
	valid := dbus.Signal{Sender: owner, Path: logindPath, Name: logindManager + ".PrepareForSleep", Body: []any{false}}
	for _, forged := range []dbus.Signal{
		{Sender: ":1.13", Path: valid.Path, Name: valid.Name, Body: valid.Body},
		{Sender: owner, Path: "/somewhere/else", Name: valid.Name, Body: valid.Body},
		{Sender: owner, Path: valid.Path, Name: valid.Name, Body: []any{true}},
		{Sender: owner, Path: valid.Path, Name: valid.Name, Body: []any{"false"}},
		{Sender: owner, Path: valid.Path, Name: valid.Name, Body: []any{false, false}},
	} {
		handler.DeliverSignal("", "", &forged)
	}
	if len(handler.changed) != 0 {
		t.Fatal("unexpected resume notification")
	}
	ownerChange := dbus.Signal{Sender: ":1.13", Path: dbusPath, Name: dbusName + ".NameOwnerChanged",
		Body: []any{logindName, owner, ":1.14"}}
	handler.DeliverSignal("", "", &ownerChange)
	if len(handler.failed) != 0 {
		t.Fatal("untrusted sender invalidated logind owner")
	}
	for range 100 {
		handler.DeliverSignal("", "", &valid)
	}
	if len(handler.changed) != 1 {
		t.Fatal("valid resume events did not coalesce")
	}
	<-handler.changed
	ownerChange.Sender = dbusName
	handler.DeliverSignal("", "", &ownerChange)
	handler.DeliverSignal("", "", &ownerChange)
	handler.DeliverSignal("", "", &valid)
	select {
	case err := <-handler.failed:
		if !errors.Is(err, errLogindOwnerChanged) {
			t.Fatal(err)
		}
	default:
		t.Fatal("trusted owner change was not delivered")
	}
	if len(handler.failed) != 0 || len(handler.changed) != 0 {
		t.Fatal("invalidated owner still accepts signals")
	}
}

func TestLogindSubscriptionCancelsStalledAuthentication(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "bus.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		source, err := subscribeLogindAt(ctx, socket)
		if source.stop != nil {
			err = errors.Join(err, source.stop())
		}
		done <- err
	}()
	client, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var data [1]byte
	if _, err := client.Read(data[:]); err != nil {
		t.Fatalf("waiting for start of authentication: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stalled authentication unexpectedly succeeded")
		}
	case <-time.After(logindSetupTimeout / 2):
		t.Fatal("cancellation did not close the authenticating connection")
	}
	if _, err := io.Copy(io.Discard, client); err != nil {
		t.Fatalf("authentication socket did not reach EOF: %v", err)
	}
}
