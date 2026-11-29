//go:build linux || darwin

package logging

import (
	"errors"

	"golang.org/x/sys/unix"
)

func lockCommandFile(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if err = unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Uid != uint32(unix.Geteuid()) || info.Nlink != 1 {
		_ = unix.Close(fd)
		return nil, errors.New("invalid command log lock")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errCommandFileBusy
		}
		return nil, err
	}
	return func() { _ = unix.Close(fd) }, nil
}
