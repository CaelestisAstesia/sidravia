// Package registrytx exposes the Windows transacted registry operations
// used by installation changes. Callers choose the hive, view and access.
package registrytx

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	ktm    = windows.NewLazySystemDLL("ktmw32.dll")
	begin  = ktm.NewProc("CreateTransaction")
	commit = ktm.NewProc("CommitTransaction")
	advapi = windows.NewLazySystemDLL("advapi32.dll")
	open   = advapi.NewProc("RegOpenKeyTransactedW")
	create = advapi.NewProc("RegCreateKeyTransactedW")
)

// Begin starts a ten-second transaction. The caller must CloseHandle even
// after Commit. Closing the last handle without committing rolls back.
func Begin() (windows.Handle, error) {
	for _, api := range []*windows.LazyProc{begin, commit, open, create} {
		if err := api.Find(); err != nil {
			return windows.InvalidHandle, err
		}
	}
	handle, _, err := begin.Call(0, 0, 0, 0, 0, 10000, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		return windows.InvalidHandle, err
	}
	return windows.Handle(handle), nil
}

func Commit(tx windows.Handle) error {
	if result, _, err := commit.Call(uintptr(tx)); result == 0 {
		return err
	}
	return nil
}

func Open(tx windows.Handle, root registry.Key, name string, access uint32) (registry.Key, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var key registry.Key
	status, _, _ := open.Call(uintptr(root), uintptr(unsafe.Pointer(path)), 0, uintptr(access), uintptr(unsafe.Pointer(&key)), uintptr(tx), 0)
	if status != 0 {
		return 0, windows.Errno(status)
	}
	return key, nil
}

// Create returns an open key and reports whether it already existed.
// The security descriptor applies only to newly created keys.
func Create(tx windows.Handle, root registry.Key, name string, access uint32, sa *windows.SecurityAttributes) (key registry.Key, existing bool, err error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	var disposition uint32
	status, _, _ := create.Call(uintptr(root), uintptr(unsafe.Pointer(path)), 0, 0, 0, uintptr(access), uintptr(unsafe.Pointer(sa)),
		uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition)), uintptr(tx), 0)
	if status != 0 {
		return 0, false, windows.Errno(status)
	}
	const createdNewKey = 1
	return key, disposition != createdNewKey, nil
}
