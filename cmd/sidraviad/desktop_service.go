package main

import (
	"context"

	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management/servicecommand"
)

// HasService has already matched the registration to this installation.
func manageDesktopService(id daemonctl.Identity, owner int, action, level string) (daemonctl.DesktopBootstrapResult, error) {
	var empty daemonctl.DesktopBootstrapResult
	exe, err := os.Executable()
	if err != nil {
		return empty, err
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 135*time.Second)
	defer cancel()
	args := []string{"service", action}
	if level != "" {
		args = append(args, "--log-level", level)
	}
	output, err := exec.CommandContext(ctx, filepath.Join(filepath.Dir(exe), "sidraviamanager"), args...).Output()
	pid, err := desktopServicePID(action, output, err)
	if err != nil {
		return empty, err
	}
	result, err := daemonctl.BootstrapManagedDesktop(id, owner)
	if err == nil && (result.Status.PID != pid || level != "" && result.Status.LogLevel != level) {
		return empty, daemonctl.ErrInvalidDesktopReply
	}
	return result, err
}

type restartFailure struct{ servicecommand.Response }

func (e *restartFailure) Error() string { return e.RestartFailureMessage() }

func desktopServicePID(action string, output []byte, runErr error) (int, error) {
	ack, err := servicecommand.Decode(output, runErr == nil)
	if runErr != nil {
		if err == nil && action == "restart" && ack.Code == "service_log_level_unconfirmed" {
			return 0, &restartFailure{ack}
		}
		return 0, errors.New("service action failed")
	}
	if err != nil || ack.DaemonPID <= 0 {
		return 0, daemonctl.ErrInvalidDesktopReply
	}
	return ack.DaemonPID, nil
}
