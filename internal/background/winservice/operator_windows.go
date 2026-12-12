package winservice

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This trial only provisions local ordinary accounts. Resolve the confirmed
// SID back to a local name before asking NetAPI about indirect memberships.
func ordinaryOperator(value string) (result error) {
	sid, err := windows.StringToSid(value)
	if err != nil || sid.String() != value {
		return ErrAccessDenied
	}
	name, domain, kind, err := sid.LookupAccount("")
	if err != nil {
		return err
	}
	var host [windows.MAX_COMPUTERNAME_LENGTH + 1]uint16
	size := uint32(len(host))
	if err := windows.GetComputerName(&host[0], &size); err != nil {
		return err
	}
	if kind != windows.SidTypeUser || !strings.EqualFold(domain, windows.UTF16ToString(host[:])) {
		return ErrAccessDenied
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	adminName, _, _, err := admins.LookupAccount("")
	if err != nil {
		return err
	}
	username, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	groups := windows.NewLazySystemDLL("netapi32.dll").NewProc("NetUserGetLocalGroups")
	if err := groups.Find(); err != nil {
		return err
	}
	var data *byte
	var count, total uint32
	const includeIndirect = 1
	status, _, _ := groups.Call(0, uintptr(unsafe.Pointer(username)), 0, includeIndirect,
		uintptr(unsafe.Pointer(&data)), 0xffffffff, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&total)))
	if data != nil {
		defer func() { result = errors.Join(result, windows.NetApiBufferFree(data)) }()
	}
	if status != 0 {
		return windows.Errno(status)
	}
	if data == nil || count == 0 || count != total {
		return ErrAccessDenied
	}
	// LOCALGROUP_USERS_INFO_0 is a single LPWSTR.
	for _, group := range unsafe.Slice((**uint16)(unsafe.Pointer(data)), count) {
		if strings.EqualFold(windows.UTF16PtrToString(group), adminName) {
			return ErrAccessDenied
		}
	}
	verified, _, _, err := windows.LookupSID("", domain+`\`+name)
	if err != nil || !windows.EqualSid(sid, verified) {
		return errors.Join(ErrAccessDenied, err)
	}
	return nil
}
