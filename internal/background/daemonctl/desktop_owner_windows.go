//go:build windows

package daemonctl

import (
	"strconv"

	"sidravia/internal/process/winproc"
)

func desktopOwnerRunning(pid int, start string) (bool, error) {
	created, err := strconv.ParseUint(start, 10, 64)
	if err != nil || pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
		return false, err
	}
	return winproc.GenerationRunning(uint32(pid), created)
}

func desktopBootstrapSupported() bool { return true }

func desktopDaemonExecutable(pid int) (string, error) {
	if pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
		return "", ErrInvalidIdentity
	}
	return winproc.ExecutablePath(uint32(pid))
}
