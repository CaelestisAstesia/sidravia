//go:build linux

package serviceswitch

import (
	"context"
	"errors"
	"time"

	"sidravia/internal/background/daemonctl"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/userservice"
	"sidravia/internal/installation/userservice/registration"
)

type LoginStartupStatus struct {
	Intent      string
	Management  string
	Changed     bool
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
		var service func(context.Context, string) (userservice.ServiceState, error)
		if layout.Namespace.IsProduction() {
			service = func(ctx context.Context, action string) (userservice.ServiceState, error) {
				if lease != nil {
					return lease.Service(ctx, action, layout, nil)
				}
				return userservice.Service(ctx, action, layout, nil)
			}
			state = observeLoginService(ctx, service)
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
		if err := ctx.Err(); err != nil {
			return err
		}
		// An explicit login change may require both systemd enablement and
		// an XDG write. Once admitted, finish or compensate under the same
		// lease even if the UI closes after the first write.
		commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		changeErr := setLoginStartup(startup, entry, state, mode, func(action string) (userservice.ServiceState, error) {
			return service(commit, action)
		})
		after := state
		if service != nil {
			verify, cancelVerify := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
			defer cancelVerify()
			after = observeLoginService(verify, service)
		}
		current, err := startup.Read()
		snapshot.Changed = err == nil && current != entry ||
			after.RegistrationKnown && after.Enabled != state.Enabled
		observe(after, current)
		if changeErr != nil {
			return errors.Join(changeErr, err)
		}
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

func observeLoginService(ctx context.Context, service func(context.Context, string) (userservice.ServiceState, error)) userservice.ServiceState {
	state, err := service(ctx, "status")
	if err != nil {
		state.Supported = false
	}
	return state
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

type switchLoginStartup struct {
	desktop  shellintegration.DesktopStartup
	original shellintegration.DesktopStartupEntry
	intent   string
}

// withSwitchLoginStartup prepares the application login handler before service
// disablement and keeps the original entry for failures before handoff.
func withSwitchLoginStartup(ctx context.Context, lease *userservice.SwitchLease,
	layout productlayout.Layout, action string, change func(switchLoginStartup) (userservice.ServiceState, error),
) (userservice.ServiceState, error) {
	if action != "register" && action != "takeover" && action != "release" && action != "unregister" {
		return change(switchLoginStartup{})
	}
	startup, err := shellintegration.NewDesktopStartup(layout)
	if err != nil {
		return userservice.ServiceState{}, err
	}
	before, err := lease.Service(ctx, "status", layout, nil)
	if err != nil {
		return before, err
	}
	if before.RecoveryBlocked {
		_, _, journalErr := userservice.PendingServiceSwitch()
		return before, errors.Join(userservice.ErrServiceJournal, journalErr)
	}
	if before.RecoveryPending {
		return before, userservice.ErrServiceRecovery
	}
	if action == "unregister" && (!before.Registered || before.Directory != layout.ExecutableDirectory) {
		return change(switchLoginStartup{})
	}
	if before.Registered {
		registered, found, err := registration.Lookup()
		layout.ServiceCacheRoot = registered.ServiceCacheRoot
		if err != nil || !found || registered != layout {
			return before, errors.Join(daemonctl.ErrModeConflict, err)
		}
	}
	original, err := startup.Read()
	if err != nil {
		return before, err
	}
	intent := startupIntent(layout, before, original)
	if intent == shellintegration.StartupConflict {
		return before, userservice.ErrServiceConflict
	}
	prepared := original
	if (action == "release" || action == "unregister") && before.Registered && intent != original.Mode {
		if err := startup.Set(original, intent); err != nil {
			return before, err
		}
		prepared, err = startup.Read()
		if err != nil || prepared.Mode != intent {
			return before, errors.Join(userservice.ErrServiceConflict, err)
		}
	}
	actual, err := change(switchLoginStartup{desktop: startup, original: prepared, intent: intent})
	if err != nil && prepared != original {
		observe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		state, observeErr := lease.Service(observe, "status", layout, nil)
		err = errors.Join(err, observeErr)
		if observeErr == nil {
			actual = state
			if state.Registered && state.RegistrationKnown && state.Directory == layout.ExecutableDirectory &&
				!state.RecoveryPending && !state.RecoveryBlocked {
				current, readErr := startup.Read()
				err = errors.Join(err, readErr)
				if readErr == nil && current == prepared {
					err = errors.Join(err, startup.Restore(prepared, original))
				}
			}
		}
	}
	return actual, err
}
