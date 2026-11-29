//go:build linux

package userservice

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"sidravia/internal/background/launch"
	"sidravia/internal/installation/internal/integrationfile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice/registration"
)

// run holds the registration transaction lock for the entire preflight,
// restart, verification and compensation.
func (op logLevelRestart) run(ctx context.Context, path string, target productlayout.Layout) (ServiceState, error) {
	if _, pending, err := loadServiceSwitch(switchPath(path)); err != nil {
		return ServiceState{}, errors.Join(ErrServiceJournal, err)
	} else if pending {
		return ServiceState{}, ErrServiceRecovery
	}
	layout, old, err := registration.Read(path)
	if err != nil || old == nil || layout.ExecutableDirectory != target.ExecutableDirectory {
		return ServiceState{}, errors.Join(ErrServiceConflict, err)
	}
	before, err := readServiceState(ctx, path, layout, true)
	before.ConfiguredLogLevel = registration.UnitLogLevel(layout, old)
	if err != nil {
		return before, err
	}
	info, err := os.Stat(filepath.Join(layout.ExecutableDirectory, "sidraviad"))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return before, errors.Join(ErrServiceUnavailable, err)
	}
	if op.level == "" {
		op.level = before.ConfiguredLogLevel
	}
	next, err := registration.EncodeWithLogLevel(layout, op.level)
	if err != nil {
		return before, err
	}
	changed := !bytes.Equal(old, next)
	if changed {
		if err := integrationfile.Save(path, next); err != nil {
			return before, registrationFileError(err)
		}
	}
	stopRequested, started := false, false
	applyErr := func() error {
		if err := reloadLogLevel(ctx, path, op.level); err != nil {
			return err
		}
		stopRequested = true
		if err := stopService(ctx, before.Running); err != nil {
			return err
		}
		// The start may commit even if the request is cancelled.
		started = true
		if err := startService(ctx); err != nil {
			return err
		}
		return op.verify(ctx, layout, op.level)
	}()
	if applyErr != nil {
		recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
		defer cancel()
		restoreErr := func() error {
			_, current, err := registration.Read(path)
			if err != nil || !bytes.Equal(current, next) {
				return errors.Join(ErrServiceConflict, err)
			}
			if started {
				if err := stopUnit(recoverCtx, false, "stop", registration.UnitName); err != nil {
					return err
				}
			}
			if changed {
				if err := integrationfile.Save(path, old); err != nil {
					return registrationFileError(err)
				}
				if err := reloadLogLevel(recoverCtx, path, before.ConfiguredLogLevel); err != nil {
					return err
				}
			}
			if stopRequested && before.Running {
				service, err := readServiceState(recoverCtx, path, layout, true)
				if err != nil || service.Running {
					return err
				}
				if err := startService(recoverCtx); err != nil {
					return err
				}
				return op.verify(recoverCtx, layout, before.ConfiguredLogLevel)
			}
			return nil
		}()
		actual, observeErr := op.status(recoverCtx, path, layout)
		return actual, errors.Join(ErrServiceLogLevel, applyErr, restoreErr, observeErr)
	}
	actual := before
	actual.Running = true
	actual.ConfiguredLogLevel = op.level
	actual.RunningLogLevel = op.level
	return actual, nil
}

func reloadLogLevel(ctx context.Context, path, level string) error {
	if _, err := control(ctx, "daemon-reload"); err != nil {
		return err
	}
	value, err := control(ctx, "show", "--property=LoadState,Environment,FragmentPath,DropInPaths", registration.UnitName)
	if err != nil {
		return err
	}
	want := launch.EnvLogLevel + "=" + level
	var loaded, owned bool
	for _, line := range strings.Split(value, "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "LoadState":
			loaded = value == "loaded"
		case "FragmentPath":
			owned = value == path
		case "DropInPaths":
			if hasCustomDropIns(value) {
				return ErrServiceConflict
			}
		case "Environment":
			for _, entry := range strings.Fields(value) {
				if entry == want {
					want = ""
				}
			}
		}
	}
	if !loaded || !owned || want != "" {
		return ErrServiceLogLevel
	}
	return nil
}

func (op logLevelRestart) verify(ctx context.Context, layout productlayout.Layout, expected string) error {
	level, err := op.runningLevel(ctx, layout)
	if err != nil || level != expected {
		return errors.Join(ErrServiceLogLevel, err)
	}
	return nil
}

func (op logLevelRestart) runningLevel(ctx context.Context, layout productlayout.Layout) (string, error) {
	pid, level, err := op.observe(ctx, layout)
	if err != nil {
		return "", err
	}
	main, err := control(ctx, "show", "--property=MainPID", "--value", registration.UnitName)
	if err != nil || pid <= 0 || main != strconv.Itoa(pid) {
		return "", errors.Join(ErrServiceConflict, err)
	}
	return level, nil
}

func (op logLevelRestart) status(ctx context.Context, path string, layout productlayout.Layout) (ServiceState, error) {
	actual, data, readErr := registration.Read(path)
	if readErr != nil {
		return ServiceState{}, readErr
	}
	state, err := readServiceState(ctx, path, actual, data != nil)
	state.ConfiguredLogLevel = registration.UnitLogLevel(actual, data)
	if err == nil && state.Running && actual == layout {
		state.RunningLogLevel, err = op.runningLevel(ctx, layout)
	}
	return state, err
}
