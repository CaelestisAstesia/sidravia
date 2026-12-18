package daemonctl

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"sidravia/internal/background/instancelock"
)

func TestConnectRegisteredServiceRejectsActiveReplacement(t *testing.T) {
	layout := registeredServiceLayout(t)
	lock, err := os.OpenFile(instancelock.RuntimeLockPath(layout.RuntimeInfoPath), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	checkIncompatibleService(t, layout)
}
