//go:build linux

package management

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func lockCleanupPreferences(path string) (func() error, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Uid != uint32(os.Geteuid()) || info.Nlink != 1 {
		_ = unix.Close(fd)
		return nil, errors.Join(err, errCleanupScopeChanged)
	}
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: 0, Len: 1}
	if err := unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &lock); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return func() error { return unix.Close(fd) }, nil
}
