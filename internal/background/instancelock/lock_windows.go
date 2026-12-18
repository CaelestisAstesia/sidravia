//go:build windows

package instancelock

import (
	"errors"

	"golang.org/x/sys/windows"

	productlayout "sidravia/internal/installation/layout"
)

var ErrBusy = errors.New("user daemon lease already held")

const accountMutexPrefix = "Global\\SidraviaData-"

// Busy observes the existing mutex objects without creating fresh ones.
func Busy(ns productlayout.Namespace, _ string) (bool, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	sid := user.User.Sid.String()
	if ns.IsProduction() {
		if busy, err := mutexExists(accountMutexPrefix + sid); busy || err != nil {
			return busy, err
		}
	}
	return mutexExists(RuntimeMutexName(sid, ns))
}

func mutexExists(name string) (bool, error) {
	wideName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false, err
	}
	handle, err := windows.OpenMutex(windows.SYNCHRONIZE, false, wideName)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, windows.CloseHandle(handle)
}

// Acquire guards production user data across logon sessions, from daemon
// startup to process shutdown.
func Acquire() (func() error, error) {
	return acquireWindows(accountMutexPrefix)
}

// AcquireLegacy guards against pre-cleanup daemon versions in this session.
func AcquireLegacy() (func() error, error) {
	return acquireWindows(runtimeMutexPrefix)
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
