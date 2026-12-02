//go:build linux

package instancelock_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"sidravia/internal/background/instancelock"
	productlayout "sidravia/internal/installation/layout"
)

func TestReadOnlyRuntimeLeaseObservation(t *testing.T) {
	ns, err := productlayout.NewNamespace("test-run")
	if err != nil {
		t.Fatal(err)
	}
	runtimePath := filepath.Join(t.TempDir(), "runtime.json")
	path := instancelock.RuntimeLockPath(runtimePath)
	if busy, err := instancelock.Busy(ns, runtimePath); busy || err != nil {
		t.Fatalf("missing lease: busy=%v err=%v", busy, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("observation created a lease: %v", err)
	}
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if busy, err := instancelock.Busy(ns, runtimePath); !busy || err != nil {
		t.Fatalf("held lease: busy=%v err=%v", busy, err)
	}
	if err := unix.Flock(fd, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if busy, err := instancelock.Busy(ns, runtimePath); busy || err != nil {
		t.Fatalf("unlocked lease: busy=%v err=%v", busy, err)
	}
}

func TestInstanceLeasePreventsConcurrentStartupAndCleansUp(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	uid := uint32(os.Geteuid())
	release, err := instancelock.AcquireAt(dir, uid)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := instancelock.AcquireAt(dir, uid); !errors.Is(err, instancelock.ErrBusy) {
		if next != nil {
			next()
		}
		release()
		t.Fatalf("competing daemon: got %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, instancelock.LeaseName)); !os.IsNotExist(err) {
		t.Fatalf("lease remained after exit: %v", err)
	}
	release, err = instancelock.AcquireAt(dir, uid)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}
