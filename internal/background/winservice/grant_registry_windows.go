package winservice

import (
	"bytes"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const previousACL = "PreviousServiceDACL"

// registry.CreateKey cannot supply a security descriptor at creation. Do
// not expose an inherited, writable key even briefly or tighten an existing one.
func createGrantKey(path, sddl string) (registry.Key, error) {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return 0, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	proc := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegCreateKeyExW")
	if err := proc.Find(); err != nil {
		return 0, err
	}
	var key registry.Key
	var disposition uint32
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	status, _, _ := proc.Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(name)), 0, 0, 0,
		registry.ALL_ACCESS|registry.WOW64_64KEY, uintptr(unsafe.Pointer(&sa)), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition)))
	if status != 0 {
		return 0, windows.Errno(status)
	}
	const createdNewKey = 1
	if disposition != createdNewKey {
		return 0, errors.Join(windows.ERROR_ALREADY_EXISTS, key.Close())
	}
	return key, nil
}

// Compare ordered ACEs, not SDDL rendering or the ACL's spare allocation.
func sameDACL(a, b *windows.SECURITY_DESCRIPTOR) bool {
	left, _, err := a.DACL()
	if err != nil || left == nil {
		return false
	}
	right, _, err := b.DACL()
	if err != nil || right == nil || left.AceCount != right.AceCount {
		return false
	}
	for i := uint32(0); i < uint32(left.AceCount); i++ {
		var x, y *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(left, i, &x) != nil || windows.GetAce(right, i, &y) != nil {
			return false
		}
		if !bytes.Equal(unsafe.Slice((*byte)(unsafe.Pointer(x)), x.Header.AceSize), unsafe.Slice((*byte)(unsafe.Pointer(y)), y.Header.AceSize)) {
			return false
		}
	}
	return true
}

func grantOperator(h windows.Handle, sid string, service *windows.SID) (result error) {
	if err := ordinaryOperator(sid); err != nil {
		return err
	}
	next, err := operatorACL(sid)
	if err != nil {
		return err
	}
	old, err := serviceACL(h)
	if err != nil {
		return err
	}
	saved := old.String()
	restore, err := windows.SecurityDescriptorFromString(saved)
	if err != nil || !sameDACL(old, restore) {
		return errors.Join(ErrAccessDenied, err)
	}
	acl := fmt.Sprintf("O:BAD:P(A;;KA;;;BA)(A;;KA;;;SY)(A;;KR;;;%s)(A;;KR;;;%s)", sid, service)
	base, err := createGrantKey(serviceKey, acl)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		result = errors.Join(result, base.Close())
		if !committed {
			result = errors.Join(result, registry.DeleteKey(registry.LOCAL_MACHINE, serviceKey))
		}
	}()
	rt, err := createGrantKey(runtimeKey, acl+fmt.Sprintf("(A;;0x2;;;%s)", service))
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, rt.Close())
		if !committed {
			result = errors.Join(result, registry.DeleteKey(registry.LOCAL_MACHINE, runtimeKey))
		}
	}()
	if err := errors.Join(checkGrantKey(base, nil), checkGrantKey(rt, service)); err != nil {
		return err
	}
	if err := base.SetStringValue(previousACL, saved); err != nil {
		return err
	}
	if err := base.SetStringValue("OperatorSID", sid); err != nil {
		return err
	}
	if err := requireStopped(h); err != nil {
		return err
	}
	current, err := serviceACL(h)
	if err != nil || !sameDACL(current, old) {
		return errors.Join(ErrAccessDenied, err)
	}
	// Record the protected original before granting START. On an uncertain
	// write, retain it unless a fresh query confirms the previous ACL.
	if err := setServiceACL(h, next); err != nil {
		after, queryErr := serviceACL(h)
		committed = queryErr != nil || !sameDACL(after, old)
		return errors.Join(err, queryErr)
	}
	committed = true
	current, err = serviceACL(h)
	if err != nil || !sameDACL(current, next) {
		return errors.Join(errors.New("operator grant requires SCM inspection"), err)
	}
	return nil
}

// A crash may leave Publication behind. Its contents are not trusted or
// used as proof of ownership. The stopped service and pipe reservation are.
func removableRuntime(subkeys uint32, names []string) bool {
	return subkeys == 0 && (len(names) == 0 || len(names) == 1 && names[0] == publicationValue)
}

func revokeOperator(h windows.Handle, sid string, service *windows.SID) (result error) {
	next, err := operatorACL(sid)
	if err != nil {
		return err
	}
	base, err := openProtectedKey(serviceKey, registry.READ, nil)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, base.Close()) }()
	actual, typ, err := base.GetStringValue("OperatorSID")
	if err != nil || typ != registry.SZ || actual != sid {
		return errors.Join(ErrAccessDenied, err)
	}
	saved, typ, err := base.GetStringValue(previousACL)
	if err != nil || typ != registry.SZ {
		return errors.Join(ErrAccessDenied, err)
	}
	original, err := windows.SecurityDescriptorFromString(saved)
	if err != nil {
		return err
	}
	stats, err := base.Stat()
	if err != nil || stats.ValueCount != 2 || stats.SubKeyCount > 1 {
		return errors.Join(ErrAccessDenied, err)
	}
	if stats.SubKeyCount == 1 {
		rt, err := openProtectedKey(runtimeKey, registry.READ, service)
		if err != nil {
			return err
		}
		info, err := rt.Stat()
		if err != nil {
			return errors.Join(err, rt.Close())
		}
		if info.ValueCount > 1 {
			return errors.Join(ErrAccessDenied, rt.Close())
		}
		names, err := rt.ReadValueNames(0)
		if err = errors.Join(err, rt.Close()); err != nil {
			return err
		}
		if !removableRuntime(info.SubKeyCount, names) {
			return ErrAccessDenied
		}
	}
	if err := requireStopped(h); err != nil {
		return err
	}
	current, err := serviceACL(h)
	if err != nil {
		return err
	}
	switch {
	case sameDACL(current, next):
		if err := setServiceACL(h, original); err != nil {
			return err
		}
		restored, err := serviceACL(h)
		if err != nil || !sameDACL(restored, original) {
			return errors.Join(errors.New("service ACL restoration unconfirmed"), err)
		}
	case sameDACL(current, original):
		// Previous removal restored SCM but was interrupted during key cleanup.
	default:
		return ErrAccessDenied
	}
	if stats.SubKeyCount == 1 {
		if err := registry.DeleteKey(registry.LOCAL_MACHINE, runtimeKey); err != nil {
			return err
		}
	}
	return registry.DeleteKey(registry.LOCAL_MACHINE, serviceKey)
}
