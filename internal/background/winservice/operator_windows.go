package winservice

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func enabledAdministrator(token windows.Token) (bool, error) {
	groups, err := token.GetTokenGroups()
	if err != nil {
		return false, err
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_ENABLED != 0 && group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return true, nil
		}
	}
	return false, nil
}

// ElevatedOperatorSID identifies the local administrator approving setup.
// An installer running as SYSTEM cannot stand in for that account.
func ElevatedOperatorSID() (string, error) {
	token := windows.GetCurrentProcessToken()
	if !token.IsElevated() {
		return "", ErrAccessDenied
	}
	admin, err := enabledAdministrator(token)
	if err != nil || !admin {
		return "", errors.Join(ErrAccessDenied, err)
	}
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	value := user.User.Sid.String()
	if err := localAdministrator(value); err != nil {
		return "", err
	}
	return value, nil
}

// ErrOperatorRecoveryRequired distinguishes a lost account or confirmed
// demotion from an inconclusive lookup. It never authorizes replacement.
var ErrOperatorRecoveryRequired = errors.New("registered operator no longer eligible")

// Daily clients use filtered tokens. Check live local group membership so
// a stale logon token cannot keep authorizing a demoted account.
func localAdministrator(value string) (result error) {
	sid, err := windows.StringToSid(value)
	if err != nil || sid.String() != value {
		return ErrAccessDenied
	}
	name, domain, kind, err := sid.LookupAccount("")
	// ERROR_NONE_MAPPED can also mean a lookup timed out. Only a
	// successful lookup can positively identify a deleted account.
	if err != nil {
		return err
	}
	if kind == windows.SidTypeDeletedAccount {
		return errors.Join(ErrAccessDenied, ErrOperatorRecoveryRequired)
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
	if count != total || (count > 0 && data == nil) {
		return ErrAccessDenied
	}
	// LOCALGROUP_USERS_INFO_0 is a single LPWSTR.
	member := false
	for _, group := range unsafe.Slice((**uint16)(unsafe.Pointer(data)), count) {
		if strings.EqualFold(windows.UTF16PtrToString(group), adminName) {
			member = true
			break
		}
	}
	verified, _, _, err := windows.LookupSID("", domain+`\`+name)
	if err != nil || !windows.EqualSid(sid, verified) {
		return errors.Join(ErrAccessDenied, err)
	}
	if !member {
		return errors.Join(ErrAccessDenied, ErrOperatorRecoveryRequired)
	}
	return nil
}
