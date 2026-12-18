//go:build linux || windows

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/userservice"
)

type managerOutput struct{ bytes.Buffer }

func (b *managerOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 65536 {
		return 0, errors.New("manager output too large")
	}
	return b.Buffer.Write(p)
}

func invokeInstallationManager(ctx context.Context, args []string) ([]byte, error) {
	if productlayout.RunningInSidraviaFlatpak() {
		return flatpakIntegrationUnavailable()
	}
	path, err := siblingExecutable("sidraviamanager")
	if err != nil {
		return nil, integrationFailure("无法确定维护工具的位置。", err)
	}
	timeout := 45 * time.Second
	if runtime.GOOS == "linux" {
		timeout = 135 * time.Second // Includes the service transaction's bounded recovery.
		signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		ctx = signalCtx
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := installationManagerCommand(ctx, path, args)
	var output managerOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("维护操作已取消或超时：%w", ctx.Err())
	}
	if err != nil && output.Len() == 0 {
		return nil, integrationFailure("维护工具无法运行，请检查安装是否完整。", err)
	}
	return output.Bytes(), err
}

func flatpakIntegrationUnavailable() ([]byte, error) {
	response, err := json.Marshal(shellintegration.Result{
		Version: 1, Code: "unsupported", Capabilities: []string{},
		UserService: &userservice.ServiceState{},
	})
	return response, errors.Join(errors.ErrUnsupported, err)
}

func installationManagerCommand(ctx context.Context, path string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	if runtime.GOOS == "linux" {
		cmd.Cancel = func() error {
			return cmd.Process.Signal(syscall.SIGTERM)
		}
		// Match the Linux GUI recovery window. At expiry os/exec kills
		// a still-running manager and closes any undrained pipes.
		cmd.WaitDelay = 60 * time.Second
	}
	return cmd
}
