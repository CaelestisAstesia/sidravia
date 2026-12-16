package securefile

import (
	"errors"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// LockPrivateDirectory pins the path below a trusted local drive until release.
// The caller selects the path from the verified account's profile. Only the
// leaf may be created, with the same protected ACL used by SecureStore. Never
// take ownership of a pre-existing directory with a different security policy.
// Release after the last store operation, including asynchronous cleanup.
func LockPrivateDirectory(path string) (func() error, error) {
	if !validDestination(path) || len(filepath.VolumeName(path)) != 2 || len(path) <= 3 || strings.Contains(path[3:], ":") {
		return nil, windows.ERROR_INVALID_NAME
	}
	owner, err := resolveWindowsOwner("")
	if err != nil {
		return nil, err
	}
	expected, err := windows.SecurityDescriptorFromString(directorySDDL(owner))
	if err != nil {
		return nil, err
	}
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
		var leaf *windows.SECURITY_DESCRIPTOR
		if current == path {
			leaf = expected
		}
		h, err := pinDirectory(current, leaf)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		handles = append(handles, h)
	}
	return release, nil
}

func pinDirectory(path string, leaf *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.FILE_TRAVERSE)
	if leaf != nil {
		attributes := windows.SecurityAttributes{SecurityDescriptor: leaf}
		attributes.Length = uint32(unsafe.Sizeof(attributes))
		if err := windows.CreateDirectory(name, &attributes); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return 0, err
		}
		access |= windows.READ_CONTROL
	}
	h, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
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
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return 0, errors.Join(err, windows.CloseHandle(h))
		}
		if actual := sd.String(); actual == "" || actual != leaf.String() {
			return 0, errors.Join(windows.ERROR_ACCESS_DENIED, windows.CloseHandle(h))
		}
	}
	return h, nil
}
