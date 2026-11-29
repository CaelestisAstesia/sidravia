//go:build linux

package instancelock_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"sidravia/internal/background/instancelock"
)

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
