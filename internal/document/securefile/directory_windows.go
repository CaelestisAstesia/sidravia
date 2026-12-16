package securefile

import (
	"errors"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PinPrivateFileDirectory pins the directories of a file below a trusted
// local drive. The caller selects a path from the verified account's profile.
// Only the immediate parent may be created. Validate the existing file before
// SecureStore can adjust its permissions. Its handle must close before atomic
// replacement, so the caller must serialize writers under this account.
// Release after the last store operation, including asynchronous cleanup.
func PinPrivateFileDirectory(path string) (func() error, error) {
	dir := filepath.Dir(path)
	if !validDestination(path) || len(filepath.VolumeName(path)) != 2 || len(dir) <= 3 ||
		!filepath.IsLocal(path[3:]) || strings.HasSuffix(path, ".") || strings.HasSuffix(path, " ") {
		return nil, windows.ERROR_INVALID_NAME
	}
	owner, err := resolveWindowsOwner("")
	if err != nil {
		return nil, err
	}
	release, err := pinPrivateDirectory(dir, owner)
	if err != nil {
		return nil, err
	}
	if err := checkPrivateFile(path, owner); err != nil {
		return nil, errors.Join(err, release())
	}
	return release, nil
}

func pinPrivateDirectory(path string, owner resolvedOwner) (func() error, error) {
	var handles []windows.Handle
	release := func() error {
		var result error
		for i := len(handles) - 1; i >= 0; i-- {
			result = errors.Join(result, windows.CloseHandle(handles[i]))
		}
		handles = nil
		return result
	}
	current := path[:3]
	for _, part := range strings.Split(path[3:], "\\") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return nil, errors.Join(windows.ERROR_INVALID_NAME, release())
		}
		current = filepath.Join(current, part)
		var leaf *resolvedOwner
		if current == path {
			leaf = &owner
		}
		h, err := pinDirectory(current, leaf)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		handles = append(handles, h)
	}
	return release, nil
}

func pinDirectory(path string, leaf *resolvedOwner) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.FILE_TRAVERSE)
	share := uint32(windows.FILE_SHARE_READ)
	if leaf != nil {
		sd, err := windows.SecurityDescriptorFromString(directorySDDL(*leaf))
		if err != nil {
			return 0, err
		}
		attributes := windows.SecurityAttributes{SecurityDescriptor: sd}
		attributes.Length = uint32(unsafe.Sizeof(attributes))
		if err := windows.CreateDirectory(name, &attributes); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return 0, err
		}
		access |= windows.READ_CONTROL
		// Atomic replacement opens the destination directory for writing.
		// Permit that open only on the private leaf. The ACL still controls
		// who may write, and no component shares delete/rename access.
		share |= windows.FILE_SHARE_WRITE
	}
	h, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return 0, errors.Join(err, windows.CloseHandle(h))
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return 0, errors.Join(windows.ERROR_ACCESS_DENIED, windows.CloseHandle(h))
	}
	if leaf != nil {
		if err := checkPrivateACL(h, *leaf, objectInheritAce|containerInheritAce); err != nil {
			return 0, errors.Join(err, windows.CloseHandle(h))
		}
	}
	return h, nil
}

func checkPrivateFile(path string, owner resolvedOwner) (result error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, windows.CloseHandle(h)) }()
	kind, err := windows.GetFileType(h)
	if err != nil {
		return err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if kind != windows.FILE_TYPE_DISK || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DEVICE|windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return windows.ERROR_ACCESS_DENIED
	}
	return checkPrivateACL(h, owner, 0)
}

func checkPrivateACL(h windows.Handle, owner resolvedOwner, flags uint8) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return verifyPrivateDescriptor(sd, owner, flags)
}

// Windows can reorder explicit allow ACEs and add the auto-inherited control
// bit. Require the protected, exact two-principal policy on the pinned object.
func verifyPrivateDescriptor(sd *windows.SECURITY_DESCRIPTOR, owner resolvedOwner, flags uint8) error {
	ptr := unsafe.Pointer(sd)
	user, group, dacl, err := win32DescriptorParts(ptr)
	if err != nil {
		return err
	}
	security, err := snapshotWindowsSecurity(ptr, user, group, dacl)
	if err != nil {
		return err
	}
	if security.ownerSID != owner.sid || security.groupSID != owner.sid || !security.daclProtected ||
		security.aceCount != 2 || len(security.allowACEs) != 2 {
		return windows.ERROR_ACCESS_DENIED
	}
	for _, sid := range []string{owner.sid, localSystemSID} {
		if security.allowACEs[sid] != fileAllAccess || security.allowACEFlags[sid] != flags {
			return windows.ERROR_ACCESS_DENIED
		}
	}
	return nil
}
