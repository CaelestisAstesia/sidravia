//go:build linux

package linuxproc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestPidfdIdentityAndExit(t *testing.T) {
	child := exec.Command("/usr/bin/sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { child.Process.Kill(); child.Wait() }()
	peer, err := Observe(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	confirmed, err := ObserveGeneration(peer.PID, peer.Start)
	if err != nil || confirmed == nil {
		t.Fatalf("observe child generation: %v", err)
	}
	defer confirmed.Close()
	if changed, err := ObserveGeneration(peer.PID, peer.Start+"0"); err != nil || changed != nil {
		t.Fatalf("wrong generation accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := peer.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	child.Wait()
	wait, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := peer.Wait(wait); err != nil {
		t.Fatal(err)
	}
	running, err := peer.Running()
	if err != nil || running {
		t.Fatal("exited generation alive", err)
	}
}

func TestZeroAndClosedProcessDoNotObserveUnownedDescriptors(t *testing.T) {
	var zero Process
	if err := zero.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := zero.Running(); !errors.Is(err, ErrPeer) {
		t.Fatal(err)
	}
	if err := zero.Wait(context.Background()); !errors.Is(err, ErrPeer) {
		t.Fatal(err)
	}
	p, err := Observe(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(context.Background()); !errors.Is(err, ErrPeer) {
		t.Fatal(err)
	}
}
