//go:build !windows

package management

import "context"

func CleanupRemovedMSI(context.Context, string, string) CleanupResult {
	return cleanupResult("unsupported", false, false)
}

func AuthorizeMSICleanup(context.Context, string, string) CleanupResult {
	return cleanupResult("unsupported", false, false)
}
