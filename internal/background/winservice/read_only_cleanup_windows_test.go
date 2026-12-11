package winservice

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func inspectSCMProbeDirectories(t *testing.T, root string) {
	t.Helper()
	var current windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_ADJUST_PRIVILEGES, &current); err != nil {
		t.Errorf("query diagnostic token: %v", err)
		return
	}
	defer current.Close()
	user, err := current.GetTokenUser()
	if err != nil {
		t.Error(err)
		return
	}
	groups, err := current.GetTokenGroups()
	if err != nil {
		t.Error(err)
		return
	}
	var enabledAdmin bool
	for _, group := range groups.AllGroups() {
		if group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			enabledAdmin = group.Attributes&windows.SE_GROUP_ENABLED != 0
		}
	}
	t.Logf("cleanup diagnostic token admin-enabled=%t account-sid=%s", enabledAdmin, user.User.Sid)

	for _, item := range []struct {
		path   string
		access uint32
	}{
		{root, 0x40}, // FILE_DELETE_CHILD,
		{filepath.Join(root, "config"), windows.DELETE},
		{filepath.Join(root, "runtime"), windows.DELETE},
	} {
		handle, err := openSCMDiagnosticDirectory(item.path, item.access)
		t.Logf("cleanup access probe role=%s desired=0x%x result=%v", filepath.Base(item.path), item.access, err)
		if err == nil {
			windows.CloseHandle(handle)
		}
	}

	var luid windows.LUID
	privilege, err := windows.UTF16PtrFromString("SeBackupPrivilege")
	if err != nil {
		t.Error(err)
		return
	}
	if err := windows.LookupPrivilegeValue(nil, privilege, &luid); err != nil {
		t.Error(err)
		return
	}
	var oldState windows.Tokenprivileges
	var changed uint32
	currentState := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}}}
	if err := windows.AdjustTokenPrivileges(current, false, &currentState, uint32(unsafe.Sizeof(oldState)), &oldState, &changed); err != nil {
		t.Errorf("enable fixture ACL inspection via SeBackupPrivilege: %v", err)
		return
	}
	defer func() {
		if err := windows.AdjustTokenPrivileges(current, false, &oldState, 0, nil, nil); err != nil {
			t.Errorf("restore diagnostic token privileges: %v", err)
		}
	}()

	for _, path := range []string{root, filepath.Join(root, "config"), filepath.Join(root, "runtime")} {
		inspectSCMDirectory(t, path)
	}
}

func openSCMDiagnosticDirectory(path string, access uint32) (windows.Handle, error) {
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(wide, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func inspectSCMDirectory(t *testing.T, path string) {
	t.Helper()
	handle, err := openSCMDiagnosticDirectory(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		t.Errorf("inspect role=%s: %v", filepath.Base(path), err)
		return
	}
	defer windows.CloseHandle(handle)
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Error(err)
		return
	}
	var facts windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &facts); err != nil {
		t.Error(err)
		return
	}
	t.Logf("cleanup DACL role=%s attributes=0x%x sddl=%s", filepath.Base(path), facts.FileAttributes, descriptor)
}
