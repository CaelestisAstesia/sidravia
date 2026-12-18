//go:build windows

package msi

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// IsInstallerServiceProcess verifies the PID with the service control manager
// using status-only access, which can be available to an ordinary user even
// when direct query access to the service process is denied.
func IsInstallerServiceProcess(pid uint32) bool {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)
	name, err := windows.UTF16PtrFromString("msiserver")
	if err != nil {
		return false
	}
	handle, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	service := mgr.Service{Handle: handle}
	defer service.Close()
	status, err := service.Query()
	return err == nil && status.State == windows.SERVICE_RUNNING && status.ProcessId == pid
}
