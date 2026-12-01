//go:build !linux && !windows

package management

import (
	"context"

	"sidravia/internal/background/daemonctl"
)

func Cleanup(context.Context, daemonctl.Identity, string, bool) CleanupResult {
	return cleanupResult("unsupported", false, true)
}
