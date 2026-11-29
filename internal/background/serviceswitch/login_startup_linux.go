//go:build linux

package serviceswitch

import (
	"context"
	"errors"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/userservice"
)

type LoginStartupStatus struct {
	Intent      string
	Management  string
	NeedsRepair bool
	Service     *userservice.ServiceState
}

// LoginStartup observes or configures login intent for one installation, using
// the registration transaction when systemd enablement may need to change.
func LoginStartup(ctx context.Context, layout productlayout.Layout, startup shellintegration.DesktopStartup, mode string) (LoginStartupStatus, error) {
	var snapshot LoginStartupStatus
	if mode == "reconcile" {
		entry, err := startup.Read()
		if err != nil || entry.Mode == shellintegration.StartupDisabled || entry.Mode == shellintegration.StartupConflict {
			mode = ""
		}
	}
	observe := func(state userservice.ServiceState, entry shellintegration.DesktopStartupEntry) {
		snapshot.Intent = startupIntent(layout, state, entry)
		snapshot.Management = "application"
		if state.Registered && state.Directory == layout.ExecutableDirectory && state.RegistrationKnown {
			snapshot.Management = "service"
		} else if !state.RegistrationKnown || state.Registered {
			snapshot.Management = ""
		}
		snapshot.NeedsRepair = snapshot.Management == "service" &&
			(entry.Mode == shellintegration.StartupDaemon || (entry.Mode == shellintegration.StartupGUI && !state.Enabled))
		if layout.Namespace.IsProduction() {
			snapshot.Service = &state
		}
	}
	apply := func(lease *userservice.SwitchLease) error {
		state := userservice.ServiceState{RegistrationKnown: true}
		var service func(string) (userservice.ServiceState, error)
		if layout.Namespace.IsProduction() {
			service = func(action string) (userservice.ServiceState, error) {
				if lease != nil {
					return lease.Service(ctx, action, layout, nil)
				}
				return userservice.Service(ctx, action, layout, nil)
			}
			state, _ = service("status") // RegistrationKnown distinguishes unavailable observation.
		}
		entry, readErr := startup.Read()
		observe(state, entry)
		if mode == "" {
			return nil
		}
		if mode == "reconcile" {
			mode = snapshot.Intent
			if mode == shellintegration.StartupDisabled || mode == shellintegration.StartupConflict {
				return nil
			}
		}
		if readErr != nil || snapshot.Intent == shellintegration.StartupConflict {
			return &shellintegration.Failure{Code: "autostart_conflict", Cause: errors.Join(userservice.ErrServiceConflict, readErr)}
		}
		if err := setLoginStartup(startup, entry, state, mode, service); err != nil {
			return err
		}
		if service != nil {
			state, _ = service("status")
		}
		entry, err := startup.Read()
		observe(state, entry)
		if err != nil || snapshot.Intent != mode || snapshot.NeedsRepair {
			return &shellintegration.Failure{Code: "autostart_verify_failed", Cause: errors.Join(userservice.ErrServiceConflict, err)}
		}
		return nil
	}
	var err error
	if mode != "" && layout.Namespace.IsProduction() {
		err = userservice.WithServiceSwitch(ctx, apply)
	} else {
		err = apply(nil)
	}
	return snapshot, err
}

func startupIntent(layout productlayout.Layout, state userservice.ServiceState, entry shellintegration.DesktopStartupEntry) string {
	if entry.Mode == shellintegration.StartupConflict || !state.RegistrationKnown ||
		state.RecoveryBlocked || state.RecoveryPending ||
		(state.Registered && (!state.Supported || state.Directory != layout.ExecutableDirectory)) {
		return shellintegration.StartupConflict
	}
	if entry.Mode != shellintegration.StartupDisabled {
		return entry.Mode
	}
	if state.Registered && state.Enabled {
		return shellintegration.StartupDaemon
	}
	return shellintegration.StartupDisabled
}

// setLoginStartup is called with the service transaction lease when production
// registration can change. The XDG writer separately holds its directory lock
// and compares the exact entry it observed before making changes.
func setLoginStartup(startup shellintegration.DesktopStartup, entry shellintegration.DesktopStartupEntry,
	state userservice.ServiceState, mode string, service func(string) (userservice.ServiceState, error),
) error {
	if !state.Registered {
		return startup.Set(entry, mode)
	}
	if mode == shellintegration.StartupDisabled {
		if state.Enabled {
			// Retain the GUI intent until systemd disablement is confirmed.
			if _, err := service("disable"); err != nil {
				return err
			}
		}
		err := startup.Set(entry, mode)
		if err != nil && state.Enabled {
			_, undo := service("enable")
			return errors.Join(err, undo)
		}
		return err
	}
	if mode == shellintegration.StartupGUI && !startup.Available(mode) {
		return &shellintegration.Failure{Code: "autostart_target_missing", Cause: userservice.ErrServiceUnavailable}
	}
	if !state.Enabled {
		if _, err := service("enable"); err != nil {
			return err
		}
	}
	desktop := mode
	if mode == shellintegration.StartupDaemon {
		desktop = shellintegration.StartupDisabled
	}
	if err := startup.Set(entry, desktop); err != nil {
		current, readErr := startup.Read()
		if !state.Enabled && readErr == nil && current.Mode != shellintegration.StartupGUI {
			_, undo := service("disable")
			err = errors.Join(err, undo)
		}
		return errors.Join(err, readErr)
	}
	return nil
}

// switchManagementLoginStartup moves the login intent while the caller holds
// the same lease used for the daemon and registration handoff.
func switchManagementLoginStartup(ctx context.Context, lease *userservice.SwitchLease,
	layout productlayout.Layout, action string, change func() (userservice.ServiceState, error),
) (userservice.ServiceState, error) {
	if action != "takeover" && action != "release" && action != "unregister" && action != "recover" {
		return change()
	}
	startup, err := shellintegration.NewDesktopStartup(layout)
	if err != nil {
		return userservice.ServiceState{}, err
	}
	before, err := lease.Service(ctx, "status", layout, nil)
	if err != nil && action != "recover" {
		return before, err
	}
	if action == "unregister" {
		if before.RecoveryBlocked {
			_, _, journalErr := userservice.PendingServiceSwitch()
			return before, errors.Join(userservice.ErrServiceJournal, journalErr)
		}
		if before.RecoveryPending {
			return before, userservice.ErrServiceRecovery
		}
		if !before.Registered || before.Directory != layout.ExecutableDirectory {
			return change()
		}
	}
	original, err := startup.Read()
	if err != nil && action != "recover" {
		return before, err
	}
	intent := startupIntent(layout, before, original)
	prepared := original
	if action != "recover" {
		if intent == shellintegration.StartupConflict {
			return before, userservice.ErrServiceConflict
		}
		if (action == "release" || action == "unregister") && before.Registered {
			if err := startup.Set(original, intent); err != nil {
				return before, err
			}
			prepared, err = startup.Read()
			if err != nil || prepared.Mode != intent {
				return before, errors.Join(userservice.ErrServiceConflict, err)
			}
		}
	}
	actual, err := change()
	if err != nil {
		if prepared != original && actual.Registered && actual.RegistrationKnown &&
			actual.Directory == layout.ExecutableDirectory && !actual.RecoveryPending && !actual.RecoveryBlocked {
			err = errors.Join(err, startup.Restore(prepared, original))
		}
		return actual, err
	}
	if action == "unregister" || !actual.Registered || actual.Directory != layout.ExecutableDirectory || !actual.RegistrationKnown {
		return actual, nil
	}
	// For takeover keep the XDG entry until systemd enablement has committed.
	// Following recovery, an exact prepared entry is also enough to reconstruct
	// the intent. A successful retry retires any redundant daemon XDG entry.
	current, err := startup.Read()
	if err != nil {
		return actual, err
	}
	if action == "recover" {
		intent = startupIntent(layout, actual, current)
	}
	if intent == shellintegration.StartupConflict || current != prepared {
		return actual, userservice.ErrServiceConflict
	}
	if err := setLoginStartup(startup, current, actual, intent, func(action string) (userservice.ServiceState, error) {
		return lease.Service(ctx, action, layout, nil)
	}); err != nil {
		observed, readErr := lease.Service(ctx, "status", layout, nil)
		return observed, errors.Join(err, readErr)
	}
	return lease.Service(ctx, "status", layout, nil)
}
