package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/installation/shellintegration"
)

func TestInstallationManagerCommandExitsNormally(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := installationManagerCommand(ctx, "/bin/sh", []string{"-c", "printf done"})
	output, err := cmd.Output()
	if err != nil || string(output) != "done" {
		t.Fatalf("output = %q, error = %v", output, err)
	}
}

func TestInstallationManagerCommandAllowsRecoveryAfterDeadline(t *testing.T) {
	recovered := filepath.Join(t.TempDir(), "recovered")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	cmd := installationManagerCommand(ctx, "/bin/sh", []string{
		"-c", `trap 'sleep .15; printf recovered > "$1"; exit 0' TERM
while :; do sleep .02; done`, "manager", recovered,
	})
	if err := cmd.Run(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want context deadline exceeded", err)
	}
	completed, err := os.ReadFile(recovered)
	if err != nil || string(completed) != "recovered" || !cmd.ProcessState.Success() {
		t.Fatalf("completed = %q, read error = %v, process = %v", completed, err, cmd.ProcessState)
	}
}

func TestInstallationManagerCommandKillsProcessIgnoringTermination(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := installationManagerCommand(ctx, "/bin/sh", []string{
		"-c", `trap '' TERM; printf ready > "$1"; exec sleep 60`, "manager", ready,
	})
	if cmd.WaitDelay != 60*time.Second {
		t.Fatalf("Linux recovery window = %s, want 60s", cmd.WaitDelay)
	}
	cmd.WaitDelay = 150 * time.Millisecond
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var err error
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	cutoff := time.Now().Add(5 * time.Second)
	for {
		if _, err = os.Stat(ready); err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || time.Now().After(cutoff) {
			t.Fatalf("waiting for manager to ignore SIGTERM: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	err = cmd.Wait()
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("Wait error = %v, process = %v, want SIGKILL", err, cmd.ProcessState)
	}
	if elapsed := time.Since(start); elapsed < cmd.WaitDelay || elapsed > 5*time.Second {
		t.Fatalf("waited %s after cancellation, want a bounded recovery window", elapsed)
	}
}

func TestFlatpakUnsupportedResponseMatchesBothManagerContracts(t *testing.T) {
	body, err := flatpakIntegrationUnavailable()
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("error = %v", err)
	}
	var integration shellintegration.Result
	if err := json.Unmarshal(body, &integration); err != nil || integration.Version != 1 ||
		integration.OK || integration.Code != "unsupported" || len(integration.Capabilities) != 0 {
		t.Fatalf("unexpected integration response: %+v, %v", integration, err)
	}
	response, err := requestManagerService(t.Context(), func(context.Context, []string) ([]byte, error) {
		return flatpakIntegrationUnavailable()
	}, servicecommand.Request{Action: "status"}, false)
	if !errors.Is(err, errors.ErrUnsupported) || response.State.Supported || response.Code != "unsupported" {
		t.Fatalf("unexpected service response: %+v, %v", response, err)
	}
}
