//go:build linux

package management

import (
	"os"
	"syscall"

	"sidravia/internal/background/instancelock"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice/registration"
)

func cleanupDataLayout(layout productlayout.Layout) (productlayout.Layout, bool, error) {
	registered, exists, err := registration.Lookup()
	if err != nil || !exists {
		return layout, false, err
	}
	if registered.Mode != productlayout.ModeInstalled || registered.ExecutableDirectory != layout.ExecutableDirectory {
		return layout, false, errCleanupScopeChanged
	}
	// Divergent XDG roots can hold independent catalogs. Require the user
	// session that owns that layout so the keyring and all paths agree.
	if registered.ConfigurationsPath != layout.ConfigurationsPath ||
		registered.RuntimeInfoPath != layout.RuntimeInfoPath {
		return layout, false, errCleanupScopeChanged
	}
	return layout, true, nil
}

func acquireCleanupLease() (func() error, error) { return instancelock.Acquire() }

func cleanupPlainPath(string) bool { return true }

func checkCleanupOwner(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && (info.IsDir() || stat.Nlink == 1)
}

func cleanupAccountAvailable() bool { return os.Geteuid() != 0 }

func cleanupBackendStopped(productlayout.Layout) bool { return true }

func cleanupRetained(productlayout.Layout) []string { return nil }
