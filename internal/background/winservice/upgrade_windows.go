package winservice

import (
	"context"
	"errors"
	"unsafe"

	"sidravia/internal/installation/msi"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// UpgradeFailure identifies a rejected read-only check without logging
// identities, descriptors, paths or error strings in the MSI log.
type UpgradeFailure struct {
	Stage int
	error
}

func (e *UpgradeFailure) Unwrap() error { return e.error }

// CheckUpgradeIntegrity runs under the Installer service. The immediate
// action validates the invoking administrator. SYSTEM is never that operator.
func CheckUpgradeIntegrity() (result error) {
	stage := 53 // deferred execution context
	defer func() {
		var failure *UpgradeFailure
		if result != nil && !errors.As(result, &failure) {
			result = &UpgradeFailure{stage, result}
		}
	}()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return errors.Join(ErrAccessDenied, err)
	}
	if present, err := msi.MachineServiceInstalled(); err != nil || !present {
		return err
	}
	stage = 44 // SCM connection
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
	stage = 45 // open service for READ_CONTROL
	h, _, err := c.open(ctx, scm, windows.READ_CONTROL|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer closeSCMHandle(h, &result)
	return checkServiceIntegrity(h, "")
}

// An unprovisioned service is valid only for an MSI replacement. Startup
// configuration additionally binds the protected grant to the caller.
func checkServiceIntegrity(h windows.Handle, operator string) (result error) {
	stage := 46 // stopped state
	defer func() {
		if result != nil {
			result = &UpgradeFailure{stage, result}
		}
	}()
	if err := requireStopped(h); err != nil {
		return err
	}
	stage = 47 // service descriptor
	current, err := serviceACL(h)
	if err != nil {
		return err
	}
	stage = 48 // protected registration
	base, err := openProtectedKey(serviceKey, registry.READ, nil)
	if operator == "" && errors.Is(err, registry.ErrNotExist) {
		return checkUnmanagedACL(current)
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, base.Close()) }()
	stage = 49 // registered SID and saved descriptor
	service, err := serviceIdentity()
	if err != nil {
		return err
	}
	sid, err := operatorFromKey(base, service)
	if err != nil {
		return err
	}
	if operator != "" && sid != operator {
		return ErrOperatorMismatch
	}
	original, stats, err := readGrant(base, sid)
	if err != nil {
		return err
	}
	if err := checkUnmanagedACL(original); err != nil {
		return err
	}
	stage = 50 // delegated DACL
	expected, err := operatorACL(sid)
	if err != nil || !sameDACL(current, expected) || stats.SubKeyCount != 1 {
		return errors.Join(ErrAccessDenied, err)
	}
	stage = 51 // runtime key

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
	stage = 52 // exact registry DACLs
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
