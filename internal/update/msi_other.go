//go:build !windows

package update

import (
	"context"
	"errors"
)

func runMSIWorker(_ []string) (bool, error) { return false, nil }

func readMSIStatus(context.Context, string, string) (any, string, error) { return nil, "", nil }

func recoverMSI(context.Context, string) (any, error) {
	return nil, errors.New("Windows Installer unavailable")
}
