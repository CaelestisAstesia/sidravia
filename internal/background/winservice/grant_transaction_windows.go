package winservice

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"sidravia/internal/installation/registrytx"
)

// A transaction covers the protected registration only. The SCM is not a
// transaction participant. Never fall back to publishing keys individually.
type grantTransaction windows.Handle

func transactGrant(change func(grantTransaction) error) (result error) {
	tx, err := registrytx.Begin()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, windows.CloseHandle(tx)) }()
	if err := change(grantTransaction(tx)); err != nil {
		return err
	}
	return registrytx.Commit(tx)
}

func (tx grantTransaction) open(path string, writer *windows.SID) (registry.Key, error) {
	key, err := registrytx.Open(windows.Handle(tx), registry.LOCAL_MACHINE, path, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		return 0, err
	}
	if err := checkGrantKey(key, writer); err != nil {
		return 0, errors.Join(err, key.Close())
	}
	return key, nil
}

func (tx grantTransaction) remove(path string) error {
	return registrytx.Delete(windows.Handle(tx), registry.LOCAL_MACHINE, path, registry.WOW64_64KEY)
}

// Supply the security descriptor at creation. Never take over a key
// that another installer or administrator already owns.
func (tx grantTransaction) create(path, sddl string) (registry.Key, error) {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	key, existing, err := registrytx.Create(windows.Handle(tx), registry.LOCAL_MACHINE, path, registry.ALL_ACCESS|registry.WOW64_64KEY, &sa)
	if err != nil {
		return 0, err
	}
	if existing {
		return 0, errors.Join(windows.ERROR_ALREADY_EXISTS, key.Close())
	}
	return key, nil
}
