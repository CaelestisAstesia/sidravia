package winservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	serviceName      = "Sidravia"
	serviceKey       = `SOFTWARE\Sidravia\Service`
	runtimeKey       = serviceKey + `\Runtime`
	publicationValue = "Publication"
)

func serviceIdentity() (*windows.SID, error) {
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+serviceName)
	return sid, err
}

// Open only provisioned keys. Validate the security descriptor on the same
// handle used for all subsequent value operations.
func openProtectedKey(path string, access uint32, writer *windows.SID) (registry.Key, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, access|registry.WOW64_64KEY|windows.READ_CONTROL)
	if err != nil {
		return 0, err
	}
	err = checkGrantKey(k, writer)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("verify service registration permissions: %w", err), k.Close())
	}
	return k, nil
}

func checkGrantKey(k registry.Key, writer *windows.SID) error {
	sd, err := windows.GetSecurityInfo(windows.Handle(k), windows.SE_REGISTRY_KEY,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err == nil {
		err = checkRegistrationACL(sd, writer)
	}
	return err
}

func registrationAdmin(sid *windows.SID) bool {
	return sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}

func checkRegistrationACL(sd *windows.SECURITY_DESCRIPTOR, writer *windows.SID) error {
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if owner == nil || !registrationAdmin(owner) || control&windows.SE_DACL_PROTECTED == 0 {
		return ErrAccessDenied
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl == nil {
		return ErrAccessDenied
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
		default:
			return ErrAccessDenied
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if registrationAdmin(sid) {
			continue
		}
		allowed := windows.ACCESS_MASK(registry.READ)
		if writer != nil && windows.EqualSid(sid, writer) {
			allowed |= registry.SET_VALUE
		}
		if ace.Mask&^allowed != 0 {
			return ErrAccessDenied
		}
	}
	return nil
}

var (
	errNoRegistration   = errors.New("operator registration absent")
	ErrOperatorMismatch = errors.New("different registered operator")
)

// CheckOperatorRegistration is a read-only preflight for the elevated
// manager. It reports whether the current operator is already registered.
// Only a missing key qualifies as absence before a grant,
// never a missing value, an invalid ACL or an inconclusive account lookup.
// Changes still enforce identity and ownership inside their own transaction.
func CheckOperatorRegistration(current string) (bool, error) {
	service, err := serviceIdentity()
	if err != nil {
		return false, err
	}
	registered, err := readOperator(service)
	if checkErr := checkRegisteredAccount(current, registered, err); checkErr != nil {
		return false, checkErr
	}
	return err == nil, nil
}

func checkRegisteredAccount(current, registered string, err error) error {
	if errors.Is(err, errNoRegistration) {
		return nil
	}
	if err != nil {
		return err
	}
	if current != registered {
		return ErrOperatorMismatch
	}
	return nil
}

func readOperator(service *windows.SID) (string, error) {
	key, err := openProtectedKey(serviceKey, registry.QUERY_VALUE, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return "", errors.Join(errNoRegistration, err)
	}
	if err != nil {
		return "", err
	}
	value, err := operatorFromKey(key, service)
	return value, errors.Join(err, key.Close())
}

func operatorFromKey(key registry.Key, service *windows.SID) (string, error) {
	value, typ, err := key.GetStringValue("OperatorSID")
	if err != nil {
		return "", err
	}
	sid, err := windows.StringToSid(value)
	if typ != registry.SZ || err != nil || sid.String() != value || windows.EqualSid(sid, service) {
		return "", ErrAccessDenied
	}
	if err := localAdministrator(value); err != nil {
		return "", fmt.Errorf("resolve service operator: %w", err)
	}
	return value, nil
}

func readPublication(service *windows.SID) (pipePublication, error) {
	key, err := openProtectedKey(runtimeKey, registry.QUERY_VALUE, service)
	if err != nil {
		return pipePublication{}, err
	}
	data, _, err := key.GetBinaryValue(publicationValue)
	if err = errors.Join(err, key.Close()); err != nil {
		return pipePublication{}, err
	}
	var p pipePublication
	if err := json.Unmarshal(data, &p); err != nil {
		return pipePublication{}, fmt.Errorf("decode service publication: %w", err)
	}
	return p, nil
}
