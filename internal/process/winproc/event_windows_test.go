//go:build windows

package winproc

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWaitForEventOrExitDetectsEarlyChildExit(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	child := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "exit /b 0")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := WaitForEventOrExit(ctx, event, child.Process); !errors.Is(err, ErrEventOwnerExited) {
		t.Fatalf("want early exit, got %v", err)
	}
	if err := windows.SetEvent(event); err != nil {
		t.Fatal(err)
	}
	if err := WaitForEventOrExit(ctx, event, child.Process); !errors.Is(err, ErrEventOwnerExited) {
		t.Fatalf("ready event must not mask a terminated worker: %v", err)
	}
	cancel()
	if err := WaitForEventOrExit(ctx, event, child.Process); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation must remain observable: %v", err)
	}
}
