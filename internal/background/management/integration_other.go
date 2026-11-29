//go:build !linux

package management

import (
	"context"

	"sidravia/internal/installation/shellintegration"
)

func RunIntegration(_ context.Context, directory string, action shellintegration.Operation, confirmation string) (shellintegration.Result, error) {
	result, err := shellintegration.Run(directory, action, confirmation)
	if result.OK {
		result.ManagementMode = "application"
		result.DaemonAutostartSupported = true
	}
	return result, err
}
