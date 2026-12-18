package winservice

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/installation/msi"
)

// SetOperatorStartup changes only the start type of the registered service.
// No service handle or configuration authority is transferred to the caller.
func SetOperatorStartup(productCode, executable, confirmedSID string, automatic bool) (result error) {
	sid, err := ElevatedOperatorSID()
	if err != nil || sid != confirmedSID {
		return errors.Join(ErrAccessDenied, err)
	}
	guard, err := reserveOperatorChange()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, guard.Close()) }()
	product, exe, current, err := msi.InstalledStartupTarget()
	if err != nil || product.Code != productCode || !strings.EqualFold(exe, executable) {
		return errors.Join(msi.ErrMachineOwnerMismatch, err)
	}
	if current == automatic {
		return ErrTransition
	}
	c, err := NewInstalledController(exe)
	if err != nil {
		return err
	}
	ctx := context.Background()
	scm, err := c.connect(ctx)
	if err != nil {
		return err
	}
	defer closeSCMHandle(scm, &result)
	h, observed, err := c.open(ctx, scm, windows.READ_CONTROL|windows.SERVICE_QUERY_STATUS|windows.SERVICE_CHANGE_CONFIG)
	if err != nil {
		return err
	}
	defer closeSCMHandle(h, &result)
	if observed != current {
		return ErrTransition
	}
	if err := checkServiceIntegrity(h, sid); err != nil {
		return err
	}
	start := uint32(mgr.StartManual)
	if automatic {
		start = mgr.StartAutomatic
	}
	// UpdateConfig would rewrite unrelated fields from a stale snapshot.
	if err := windows.ChangeServiceConfig(h, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil); err != nil {
		return err
	}
	actual, err := c.verifyInstalled(h)
	if err != nil {
		return err
	}
	if actual != automatic {
		return ErrTransition
	}
	return nil
}
