package winservice

import (
	"errors"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/background/instancelock"
	"sidravia/internal/installation/msi"
)

// GrantOperator provisions a fresh operator registration. The elevated caller
// must explicitly confirm its own local administrator SID before calling.
func GrantOperator(productCode, executable, confirmedSID string) error {
	return changeOperator(productCode, executable, confirmedSID, true)
}

// RevokeOperator removes only this operator's grant. A change of operator
// requires a separate successful revocation before a fresh grant.
func RevokeOperator(productCode, executable, confirmedSID string) error {
	return changeOperator(productCode, executable, confirmedSID, false)
}

func changeOperator(code, exe, sid string, grant bool) (result error) {
	current, err := ElevatedOperatorSID()
	if err != nil || sid != current {
		return errors.Join(ErrAccessDenied, err)
	}
	if grant {
		release, err := instancelock.Acquire()
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, release()) }()
	}
	guard, err := reserveOperatorChange()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, guard.Close()) }()
	access := uint32(windows.SC_MANAGER_CONNECT)
	if grant {
		access |= windows.SC_MANAGER_CREATE_SERVICE
	}
	scm, err := windows.OpenSCManager(nil, nil, access)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, windows.CloseServiceHandle(scm)) }()
	name, err := windows.UTF16PtrFromString(serviceName)
	if err != nil {
		return err
	}
	// Pin the registration before the MSI owner inspects the service by name.
	h, err := windows.OpenService(scm, name, windows.READ_CONTROL|windows.WRITE_DAC|windows.SERVICE_QUERY_STATUS|windows.DELETE)
	defer func() {
		if h != 0 {
			result = errors.Join(result, windows.CloseServiceHandle(h))
		}
	}()
	if grant && errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		product, path, verifyErr := msi.InstalledServiceTarget()
		if verifyErr != nil || product.Code != code || path != exe {
			return errors.Join(msi.ErrMachineOwnerMismatch, verifyErr)
		}
		manager := mgr.Mgr{Handle: scm}
		created, createErr := manager.CreateService(serviceName, exe, mgr.Config{
			ServiceType: windows.SERVICE_WIN32_OWN_PROCESS, StartType: mgr.StartManual, ErrorControl: mgr.ErrorNormal,
			ServiceStartName: `NT SERVICE\Sidravia`,
		}, "--windows-service", serviceName)
		if createErr != nil {
			return createErr
		}
		h = created.Handle
		defer func() {
			if result != nil {
				// Keep partial grants and uncertain state recoverable via revoke.
				if registered, e := CheckOperatorRegistration(sid); e == nil && !registered && requireStopped(h) == nil {
					result = errors.Join(result, windows.DeleteService(h))
				}
			}
		}()
	} else if err != nil {
		return err
	}

	if err := msi.CheckStoppedMachineService(code, exe); err != nil {
		return err
	}
	if err := requireStopped(h); err != nil {
		return err
	}
	service, err := serviceIdentity()
	if err != nil {
		return err
	}
	if grant {
		return grantOperator(h, sid, service)
	}
	if err := revokeOperator(h, sid, service); err != nil {
		return err
	}
	return windows.DeleteService(h)
}

// Serialize grant, revocation and startup changes before checking mutable
// state. This first-instance reservation also excludes a live listener.
// Never accept here. Process exit releases it even after a crash.
func reserveOperatorChange() (net.Listener, error) {
	return winio.ListenPipe(servicePipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;BA)(A;;GA;;;SY)"})
}

func requireStopped(h windows.Handle) error {
	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(h, &status); err != nil {
		return err
	}
	if status.CurrentState != windows.SERVICE_STOPPED {
		return ErrTransition
	}
	return nil
}

func operatorACL(sid string) (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.StringToSid(sid)
	if err != nil || user.String() != sid {
		return nil, ErrAccessDenied
	}
	const rights = windows.SERVICE_START | windows.SERVICE_STOP | windows.SERVICE_QUERY_STATUS | windows.SERVICE_QUERY_CONFIG
	return windows.SecurityDescriptorFromString(fmt.Sprintf("D:(A;;0x%[1]X;;;BA)(A;;0x%[1]X;;;SY)(A;;0x%[2]X;;;%[3]s)", windows.SERVICE_ALL_ACCESS, rights, sid))
}

func serviceACL(h windows.Handle) (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.GetSecurityInfo(h, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION)
}

func setServiceACL(h windows.Handle, sd *windows.SECURITY_DESCRIPTOR) error {
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.Join(ErrAccessDenied, err)
	}
	return windows.SetSecurityInfo(h, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
