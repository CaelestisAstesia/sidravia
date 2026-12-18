package daemonctl

import (
	"testing"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/instancelock"
)

func TestConnectRegisteredServiceRejectsActiveReplacement(t *testing.T) {
	layout := registeredServiceLayout(t)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(instancelock.RuntimeMutexName(user.User.Sid.String(), layout.Namespace))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if handle != 0 {
		defer windows.CloseHandle(handle)
	}
	if err != nil {
		t.Fatal(err)
	}
	checkIncompatibleService(t, layout)
}
