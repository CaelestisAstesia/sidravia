//go:build !linux

package management

import (
	"context"
	"runtime"

	"sidravia/internal/installation/shellintegration"
)

func RunIntegration(_ context.Context, directory string, action shellintegration.Operation, confirmation string) (shellintegration.Result, error) {
	if action == shellintegration.LayoutStatus {
		return installationStatus(directory)
	}
	if runtime.GOOS != "windows" || (action == shellintegration.RemoveMSIIntegration || action == shellintegration.RestoreMSIIntegration) {
		return shellintegration.Run(directory, action, confirmation)
	}
	installation, err := installationStatus(directory)
	if err != nil {
		return installation, err
	}
	result, err := shellintegration.Run(directory, action, confirmation)
	result.Installation = installation.Installation
	if result.OK {
		result.ManagementMode = "application"
		result.DaemonAutostartSupported = true
	}
	return result, err
}
