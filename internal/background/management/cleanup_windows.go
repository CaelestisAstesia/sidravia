//go:build windows

package management

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/instancelock"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/process/winproc"
)

func cleanupDataLayout(layout productlayout.Layout) (productlayout.Layout, bool, error) {
	return layout, false, nil
}

func acquireCleanupLease() (func() error, error) {
	release, err := instancelock.Acquire()
	if err != nil {
		return nil, err
	}
	legacy, err := instancelock.AcquireLegacy()
	if err != nil {
		return nil, errors.Join(err, release())
	}
	return func() error { return errors.Join(legacy(), release()) }, nil
}

func cleanupPlainPath(path string) bool { return winproc.CheckPlainPath(path) == nil }

func checkCleanupOwner(path string, info os.FileInfo) bool {
	if !cleanupPlainPath(path) {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return false
	}
	if info.IsDir() {
		return true
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	return winproc.CheckSingleLink(file) == nil
}

func cleanupAccountAvailable() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) &&
		!user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) && !user.User.Sid.IsWellKnown(windows.WinNetworkServiceSid)
}

func cleanupBackendStopped(layout productlayout.Layout) bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	err = windows.Process32First(snapshot, &entry)
	for err == nil {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "sidraviad.exe") {
			handle, procErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
			if !errors.Is(procErr, windows.ERROR_INVALID_PARAMETER) {
				if procErr != nil || !separateWindowsBackend(handle, entry.ProcessID, layout) {
					return false
				}
			}
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	return errors.Is(err, windows.ERROR_NO_MORE_FILES)
}

func separateWindowsBackend(handle windows.Handle, pid uint32, layout productlayout.Layout) bool {
	defer windows.CloseHandle(handle)
	var token windows.Token
	if err := windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	owner, ownerErr := token.GetTokenUser()
	if err != nil || ownerErr != nil {
		return false
	}
	if !current.User.Sid.Equals(owner.User.Sid) {
		return true
	}
	image, err := winproc.ExecutablePath(pid)
	if err != nil {
		return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	directory := filepath.Dir(image)
	if strings.EqualFold(directory, layout.ExecutableDirectory) {
		return false
	}
	facts, err := productlayout.Inspect(directory)
	return err == nil && facts.DataMode == productlayout.ModePortable
}

func cleanupRetained(layout productlayout.Layout) []string {
	cache := filepath.Dir(layout.RuntimeInfoPath)
	var retained []string
	if _, err := os.Lstat(filepath.Join(cache, "announcement-webview")); !errors.Is(err, os.ErrNotExist) {
		retained = append(retained, "shared_announcement_cache")
	}
	entries, err := os.ReadDir(filepath.Join(cache, "updates"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return append(retained, "msi_recovery_records")
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "msi-") {
			return append(retained, "msi_recovery_records")
		}
	}
	return retained
}
