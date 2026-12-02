//go:build !windows && !linux

package logdirectory

func openLogDirectoryNative(string) error { return errLogDirectoryUnsupported }
