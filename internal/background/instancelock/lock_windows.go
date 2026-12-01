//go:build windows

package instancelock

import (
	"errors"

	"golang.org/x/sys/windows"
)

var ErrBusy = errors.New("user daemon lease already held")

// Acquire guards production user data across logon sessions, from daemon
// startup to process shutdown.
func Acquire() (func() error, error) {
	return acquireWindows("Global\\SidraviaData-")
}

// AcquireLegacy guards against pre-cleanup daemon versions in this session.
func AcquireLegacy() (func() error, error) {
	return acquireWindows("Local\\Sidravia-")
}

func acquireWindows(prefix string) (func() error, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(prefix + user.User.Sid.String())
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() error { return windows.CloseHandle(handle) }, nil
}
