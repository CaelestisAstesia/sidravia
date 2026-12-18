//go:build linux

// Package instancelock arbitrates production daemon launches and registration.
package instancelock

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	productlayout "sidravia/internal/installation/layout"
)

const LeaseName = ".sidravia-daemon.lock"

var ErrBusy = errors.New("user daemon lease already held")

func RuntimeLockPath(runtimeInfoPath string) string { return runtimeInfoPath + ".lock" }

// Busy observes the existing account and runtime locks without creating files.
func Busy(ns productlayout.Namespace, runtimeInfoPath string) (bool, error) {
	if ns.IsProduction() && !productlayout.RunningInSidraviaFlatpak() {
		home, err := productlayout.AccountHome(os.Geteuid())
		if err != nil {
			return false, err
		}
		if busy, err := fileBusy(filepath.Join(home, LeaseName)); busy || err != nil {
			return busy, err
		}
	}
	return fileBusy(RuntimeLockPath(runtimeInfoPath))
}

func fileBusy(path string) (bool, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unix.Close(fd)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return false, err
	}
	if info.Uid != uint32(os.Geteuid()) || info.Mode != unix.S_IFREG|0600 || info.Size != 0 || info.Nlink != 1 {
		return false, errors.New("invalid daemon instance lock")
	}
	err = unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

func Acquire() (func() error, error) {
	uid := os.Geteuid()
	home, err := productlayout.AccountHome(uid)
	if err != nil {
		return nil, err
	}
	dir, err := unix.Open(home, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	release, err := AcquireAt(dir, uint32(uid))
	if err != nil {
		unix.Close(dir)
		return nil, err
	}
	return func() error { return errors.Join(release(), unix.Close(dir)) }, nil
}

func AcquireAt(dir int, uid uint32) (func() error, error) {
	var root unix.Stat_t
	if err := unix.Fstat(dir, &root); err != nil {
		return nil, err
	}
	if root.Uid != uid || root.Mode&0022 != 0 {
		return nil, errors.New("invalid account home ownership or permissions")
	}
	fd, err := unix.Openat(dir, LeaseName,
		unix.O_CREAT|unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	locked := false
	defer func() {
		if !locked {
			unix.Close(fd)
		}
	}()
	var actual unix.Stat_t
	if err := unix.Fstat(fd, &actual); err != nil {
		return nil, err
	}
	if actual.Uid != uid || actual.Mode != unix.S_IFREG|0600 || actual.Size != 0 || actual.Nlink != 1 {
		return nil, errors.New("invalid account instance lease")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	// An opener may still hold the old inode after the previous owner unlinks
	// it. Compare with the current directory entry after locking to reject it.
	matches := func() error {
		var current unix.Stat_t
		if err := unix.Fstatat(dir, LeaseName, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if current.Dev != actual.Dev || current.Ino != actual.Ino {
			return ErrBusy
		}
		return nil
	}
	if err := matches(); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, ErrBusy
		}
		return nil, err
	}
	locked = true
	return func() error {
		if err := matches(); err != nil {
			return errors.Join(err, unix.Close(fd))
		}
		return errors.Join(unix.Unlinkat(dir, LeaseName, 0), unix.Close(fd))
	}, nil
}
