package winservice

import (
	"context"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// CheckUpgradeOperator is the read-only part of both machine replacement
// checks. MSI verifies the executable and installed owners separately.
func CheckUpgradeOperator() (result error) {
	sid, err := ElevatedOperatorSID()
	if err != nil {
		return err
	}
	c, err := NewController(serviceName)
	if err != nil {
		return err
	}
	ctx := context.Background()
	scm, err := c.connect(ctx)
	if err != nil {
		return err
	}
	defer closeSCMHandle(scm, &result)
	h, err := c.open(ctx, scm, windows.READ_CONTROL|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer closeSCMHandle(h, &result)
	if err := requireStopped(h); err != nil {
		return err
	}
	current, err := serviceACL(h)
	if err != nil {
		return err
	}
	base, err := openProtectedKey(serviceKey, registry.READ, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return checkUnmanagedACL(current)
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, base.Close()) }()
	original, stats, err := readGrant(base, sid)
	if err != nil {
		return err
	}
	if err := checkUnmanagedACL(original); err != nil {
		return err
	}
	expected, err := operatorACL(sid)
	if err != nil || !sameDACL(current, expected) || stats.SubKeyCount != 1 {
		return errors.Join(ErrAccessDenied, err)
	}
	service, err := serviceIdentity()
	if err != nil {
		return err
	}
	rt, err := openProtectedKey(runtimeKey, registry.READ, service)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rt.Close()) }()
	info, err := rt.Stat()
	if err != nil || info.ValueCount != 0 || info.SubKeyCount != 0 {
		return errors.Join(ErrAccessDenied, err)
	}
	// Revocation can repair partially provisioned keys. An upgrade must
	// preserve the actual service and operator access, not just a safe subset.
	baseACL, rtACL := grantKeyACLs(sid, service)
	return errors.Join(checkUpgradeKey(base, baseACL), checkUpgradeKey(rt, rtACL))
}

func checkUpgradeKey(key registry.Key, sddl string) error {
	expected, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	actual, err := windows.GetSecurityInfo(windows.Handle(key), windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION)
	if err != nil || !sameDACL(actual, expected) {
		return errors.Join(ErrAccessDenied, err)
	}
	return nil
}

// Both an unregistered service and the saved pre-grant descriptor must
// remain administrable without retaining delegated control. Windows can
// vary the observer ACEs and their ordering between installations.
func checkUnmanagedACL(sd *windows.SECURITY_DESCRIPTOR) error {
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errors.Join(ErrAccessDenied, err)
	}
	const readOnly = windows.READ_CONTROL | windows.SERVICE_QUERY_STATUS | windows.SERVICE_QUERY_CONFIG | windows.SERVICE_ENUMERATE_DEPENDENTS | windows.SERVICE_INTERROGATE
	var admins, system windows.ACCESS_MASK
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			return ErrAccessDenied
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		switch {
		case sid.IsWellKnown(windows.WinBuiltinAdministratorsSid):
			admins |= ace.Mask
		case sid.IsWellKnown(windows.WinLocalSystemSid):
			system |= ace.Mask
		case sid.IsWellKnown(windows.WinInteractiveSid), sid.IsWellKnown(windows.WinServiceSid):
			// SCM defaults allow these groups to send custom notifications.
			if ace.Mask&^(readOnly|windows.SERVICE_USER_DEFINED_CONTROL) != 0 {
				return ErrAccessDenied
			}
		case ace.Mask&^readOnly != 0:
			return ErrAccessDenied
		}
	}
	const required = windows.SERVICE_QUERY_STATUS | windows.SERVICE_START | windows.SERVICE_STOP
	if admins&windows.SERVICE_ALL_ACCESS != windows.SERVICE_ALL_ACCESS || system&required != required {
		return ErrAccessDenied
	}
	return nil
}
