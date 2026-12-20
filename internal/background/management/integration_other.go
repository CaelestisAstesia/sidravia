//go:build !linux

package management

import (
	"context"

	"sidravia/internal/installation/shellintegration"
)

func RunIntegration(_ context.Context, directory string, action shellintegration.Operation, confirmation string) (shellintegration.Result, error) {
	if action == shellintegration.LayoutStatus {
		return installationStatus(directory)
	}
	return shellintegration.Run(directory, action, confirmation)
}
