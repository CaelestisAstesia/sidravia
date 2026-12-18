package application

import (
	"context"
	"slices"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/installation/change"
	"sidravia/internal/ipc/contract"
)

// prepareMaintenance publishes the freeze while holding the application
// mutation lock. The IPC handler retains ownership of the coordinator handle.
func (application *Application) prepareMaintenance(ctx context.Context, options launchcontract.Options, input contract.UpdatePreparePayload, state *maintenanceState) error {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	if input.ManagedGUIUpdate {
		err := state.PrepareManagedGUI(input.OperationID, *input.Interactive, time.Now())
		if err == nil {
			application.maintenanceActive.Store(true)
		}
		return err
	}
	view, err := application.listSessionViewLocked(ctx)
	if err != nil {
		return err
	}
	intent := maintenance.Intent{Mode: string(options.Mode), SessionMode: options.SessionMode}
	for _, s := range view.Sessions {
		if s.Intent != session.MaintainAuthentication {
			continue
		}
		if s.ConfigurationID == "" {
			if input.ServiceSwitch && !input.InterruptOneShot {
				return change.ErrInvalid
			}
			intent.InterruptedOneShot++
			continue
		}
		if options.SessionMode == contract.SessionMulti {
			intent.ConfigurationIDs = append(intent.ConfigurationIDs, string(s.ConfigurationID))
			continue
		}
		if intent.Maintain {
			return change.ErrInvalid
		}
		intent.Maintain = true
		intent.ConfigurationID = string(s.ConfigurationID)
	}
	slices.Sort(intent.ConfigurationIDs)
	if err == nil {
		if input.ServiceSwitch {
			err = state.PrepareServiceSwitch(input.OperationID, intent, time.Now())
		} else {
			err = state.Prepare(input.OperationID, *input.Interactive, intent, time.Now(), input.ConfirmTemporary)
		}
	}
	if err == nil {
		application.maintenanceActive.Store(true)
	}
	return err
}
