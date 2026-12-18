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

func grantOperator(h windows.Handle, sid string, service *windows.SID) error {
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
	// Publish a complete rollback record before granting START. If the
	// process dies between these operations, RevokeOperator also accepts
	// the original, unchanged SCM DACL.
	if err := transactGrant(func(tx grantTransaction) error {
		return stageGrant(tx, h, sid, service, old, saved)
	}); err != nil {
		return err
	}
	if err := confirmGrantTarget(h, old); err != nil {
		return err
	}
	if err := setServiceACL(h, next); err != nil {
		// A failed native call can have an uncertain outcome. Leave the
		// recovery record intact unless the original ACL is confirmed.
		after, queryErr := serviceACL(h)
		if queryErr != nil || !sameDACL(after, old) {
			return errors.Join(err, queryErr)
		}
		return errors.Join(err, revokeOperator(h, sid, service))
	}
	current, err := serviceACL(h)
	if err != nil || !sameDACL(current, next) {
		return errors.Join(errors.New("operator grant requires SCM inspection"), err)
	}
	return nil
}

func grantKeyACLs(sid string, service *windows.SID) (string, string) {
	acl := fmt.Sprintf("O:BAD:P(A;;KA;;;BA)(A;;KA;;;SY)(A;;KR;;;%s)(A;;KR;;;%s)", sid, service)
	return acl, acl + fmt.Sprintf("(A;;0x2;;;%s)", service)
}

func stageGrant(tx grantTransaction, h windows.Handle, sid string, service *windows.SID, old *windows.SECURITY_DESCRIPTOR, saved string) (result error) {
	acl, runtimeACL := grantKeyACLs(sid, service)
	base, err := tx.create(serviceKey, acl)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, base.Close()) }()
	rt, err := tx.create(runtimeKey, runtimeACL)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rt.Close()) }()
	if err := errors.Join(checkGrantKey(base, nil), checkGrantKey(rt, service)); err != nil {
		return err
	}
	if err := base.SetStringValue(previousACL, saved); err != nil {
		return err
	}
	if err := base.SetStringValue("OperatorSID", sid); err != nil {
		return err
	}
	return confirmGrantTarget(h, old)
}

func confirmGrantTarget(h windows.Handle, old *windows.SECURITY_DESCRIPTOR) error {
	if err := requireStopped(h); err != nil {
		return err
	}
	current, err := serviceACL(h)
	if err != nil || !sameDACL(current, old) {
		return errors.Join(ErrAccessDenied, err)
	}
	return nil
}

// A crash may leave Publication behind. Its contents are not trusted or
// used as proof of ownership. The stopped service and pipe reservation are.
func removableRuntime(subkeys uint32, names []string) bool {
	return subkeys == 0 && (len(names) == 0 || len(names) == 1 && names[0] == publicationValue)
}

func revokeOperator(h windows.Handle, sid string, service *windows.SID) error {
	return transactGrant(func(tx grantTransaction) error {
		return stageRevocation(tx, h, sid, service)
	})
}

func readGrant(base registry.Key, sid string) (*windows.SECURITY_DESCRIPTOR, *registry.KeyInfo, error) {
	actual, typ, err := base.GetStringValue("OperatorSID")
	if err != nil || typ != registry.SZ || actual != sid {
		return nil, nil, errors.Join(ErrAccessDenied, err)
	}
	saved, typ, err := base.GetStringValue(previousACL)
	if err != nil || typ != registry.SZ {
		return nil, nil, errors.Join(ErrAccessDenied, err)
	}
	original, err := windows.SecurityDescriptorFromString(saved)
	if err != nil {
		return nil, nil, err
	}
	stats, err := base.Stat()
	if err != nil || stats.ValueCount != 2 || stats.SubKeyCount > 1 {
		return nil, nil, errors.Join(ErrAccessDenied, err)
	}

	return original, stats, nil
}

func stageRevocation(tx grantTransaction, h windows.Handle, sid string, service *windows.SID) (result error) {
	next, err := operatorACL(sid)
	if err != nil {
		return err
	}
	base, err := tx.open(serviceKey, nil)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, base.Close()) }()
	original, stats, err := readGrant(base, sid)
	if err != nil {
		return err
	}
	if stats.SubKeyCount == 1 {
		rt, err := tx.open(runtimeKey, service)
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
	// Stage both deletions before changing SCM. A deletion error must not
	// leave the operator without control while the grant is still visible.
	// Only commit after confirming the original service permissions.
	if !sameDACL(current, next) && !sameDACL(current, original) {
		return ErrAccessDenied
	}
	if stats.SubKeyCount == 1 {
		if err := tx.remove(runtimeKey); err != nil {
			return err
		}
	}
	if err := tx.remove(serviceKey); err != nil {
		return err
	}
	if sameDACL(current, original) {
		// A previous attempt may have restored SCM before being interrupted.
		return nil
	}

	if err := setServiceACL(h, original); err != nil {
		return err
	}
	restored, err := serviceACL(h)
	if err != nil || !sameDACL(restored, original) {
		return errors.Join(errors.New("service ACL restoration unconfirmed"), err)
	}
	return nil
}
