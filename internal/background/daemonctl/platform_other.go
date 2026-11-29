//go:build !windows && !linux

package daemonctl

func desktopOwnerRunning(int, string) (bool, error) { return false, ErrDesktopUnsupported }

func desktopBootstrapSupported() bool { return false }
