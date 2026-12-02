//go:build linux

package serviceswitch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"sidravia/internal/background/daemonctl"
	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/logging"
	"sidravia/internal/background/maintenance"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"

	"sidravia/internal/installation/userservice"
	"sidravia/internal/installation/userservice/registration"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/process/linuxproc"
)

func SwitchService(ctx context.Context, identity daemonctl.Identity, action string, owner int, interruptOneShot bool) (userservice.ServiceState, error) {
	var empty userservice.ServiceState
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	ns, err := productlayout.NewNamespace(os.Getenv(launchcontract.EnvNamespace))
	if err != nil || !ns.IsProduction() {
		return empty, errors.Join(userservice.ErrServiceUnavailable, err)
	}
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return empty, err
	}
	var result userservice.ServiceState
	err = userservice.WithServiceSwitch(ctx, func(lease *userservice.SwitchLease) error {
		var operationErr error
		result, operationErr = withSwitchLoginStartup(ctx, lease, layout, action, func(login switchLoginStartup) (userservice.ServiceState, error) {
			if action == "unregister" && login.intent == "" {
				return lease.Service(ctx, action, layout, nil)
			}
			return switchService(ctx, lease, identity, layout, ns, action, owner, interruptOneShot, login)
		})
		return operationErr
	})
	return result, err
}

func switchService(ctx context.Context, lease *userservice.SwitchLease, identity daemonctl.Identity,
	layout productlayout.Layout, ns productlayout.Namespace, action string, owner int, interruptOneShot bool, login switchLoginStartup,
) (userservice.ServiceState, error) {
	var empty userservice.ServiceState
	logger := logging.Process(ctx)
	phase := "read_switch_journal"
	logger.Debug("核对后台切换现场", "event", "service_switch_phase", "phase", phase)
	state, pending, err := userservice.PendingServiceSwitch()
	if err != nil {
		if action == "discard-damaged" && errors.Is(err, userservice.ErrServiceJournalDamaged) {
			return lease.Service(ctx, "discard-damaged", layout, nil)
		}
		return empty, errors.Join(userservice.ErrServiceJournal, err)
	}
	if action == "discard-damaged" {
		return empty, userservice.ErrServiceJournal
	}
	if pending && state.Mode == "replacement" {
		if state.Layout.ExecutableDirectory != layout.ExecutableDirectory && state.TargetDirectory != layout.ExecutableDirectory {
			return empty, userservice.ErrServiceRecovery
		}
		switch action {
		case "recover":
			return recoverReplacement(ctx, lease, state)
		case "discard":
			return discardReplacement(ctx, lease, state)
		default:
			return empty, userservice.ErrServiceRecovery
		}
	}
	if action == "discard" {
		return empty, userservice.ErrServiceRecovery
	}
	registered, found, err := registration.Lookup()
	if err != nil {
		return empty, err
	}
	if found {
		layout.ServiceCacheRoot = registered.ServiceCacheRoot
		if registered != layout {
			return empty, daemonctl.ErrModeConflict
		}
	}
	if pending && action == "recover" {
		if state.Layout.ExecutableDirectory != layout.ExecutableDirectory ||
			state.Layout.ConfigurationsPath != layout.ConfigurationsPath || state.Layout.RuntimeInfoPath != layout.RuntimeInfoPath {
			return empty, userservice.ErrServiceRecovery
		}
		if !found && state.Mode == string(launchcontract.ModeSystemd) {
			// Restoring an unregistered portable service must re-use the cache
			// root captured by its previous registration.
			layout = state.Layout
		}
	}
	service := func(ctx context.Context, action string) (userservice.ServiceState, error) {
		return lease.Service(ctx, action, layout, func(ctx context.Context, layout productlayout.Layout) error {
			return daemonctl.WaitForService(ctx, identity, layout)
		})
	}
	if pending && action == "recover" {
		if err := lease.Reload(ctx); err != nil {
			return empty, err
		}
	}
	before, err := service(ctx, "status")
	if err != nil {
		return before, err
	}
	syncLogin := func(ctx context.Context, state userservice.ServiceSwitch, expect *shellintegration.DesktopStartupEntry) error {
		if state.LoginIntent == "" {
			return nil
		}
		// Recovery binds the exact XDG root selected before changing modes.
		manager, _ := productlayout.SystemPackage(layout)
		desktop := shellintegration.DesktopStartup{Root: state.LoginRoot, Directory: layout.ExecutableDirectory, Package: manager}
		current, err := desktop.Read()
		if err != nil || current.Mode == shellintegration.StartupConflict || (expect != nil && *expect != current) {
			return errors.Join(userservice.ErrServiceConflict, err)
		}
		actual, err := service(ctx, "status")
		if err != nil {
			return err
		}
		return setLoginStartup(desktop, current, actual, state.LoginIntent, func(action string) (userservice.ServiceState, error) {
			return service(ctx, action)
		})
	}
	finish := func(ctx context.Context, expect *shellintegration.DesktopStartupEntry) error {
		if err := syncLogin(ctx, state, expect); err != nil {
			return err
		}
		return lease.Clear(ctx)
	}
	probeCurrent := func(ctx context.Context, inSystemd bool) (daemonctl.ProbeResult, error) {
		var result daemonctl.ProbeResult
		var err error
		if inSystemd {
			result, err = daemonctl.ProbeRegisteredService(ctx, identity, layout)
		} else {
			result, err = daemonctl.ProbeApplication(ctx, identity, ns)
		}
		if err == nil && result.Status != nil && result.Status.SessionMode == contract.SessionMulti {
			return result, daemonctl.ErrModeConflict
		}
		return result, err
	}
	stop := func(ctx context.Context, inSystemd bool, running daemonctl.ProbeResult) error {
		if running.State == daemonctl.ProbeIncompatible {
			return daemonctl.ErrIncompatibleGeneration
		}
		if running.State != daemonctl.ProbeReachable {
			if inSystemd {
				_, err := service(ctx, "stop")
				return err
			}
			return nil
		}
		proc, err := linuxproc.Observe(running.Info.PID)
		if err != nil {
			return err
		}
		defer proc.Close()
		if proc.Executable != filepath.Join(layout.ExecutableDirectory, "sidraviad") {
			return daemonctl.ErrModeConflict
		}
		if inSystemd {
			_, err = service(ctx, "stop")
		} else {
			peer, connErr := daemonctl.Connect(ctx, identity, running.Info)
			if connErr != nil {
				return connErr
			}
			response, requestErr := peer.Call(ctx, contract.MethodDaemonStop, json.RawMessage("{}"))
			_ = peer.Close()
			if requestErr == nil && !response.OK {
				return daemonctl.ErrModeConflict
			}
			// A fast shutdown can close the transport before the reply. The
			// pinned process and the startup lease still prove it is gone.
			err = requestErr
		}
		if inSystemd && err != nil {
			return err
		}
		wait, cancel := context.WithTimeout(ctx, 17*time.Second)
		defer cancel()
		if waitErr := proc.Wait(wait); waitErr != nil {
			return errors.Join(err, waitErr)
		}
		return nil
	}
	launchTarget := func(ctx context.Context, systemd bool, owner int, state userservice.ServiceSwitch, restoring bool) error {
		if systemd {
			action := "start"
			if restoring {
				action = "recover-start"
			}
			if _, err := service(ctx, action); err != nil {
				return err
			}
		} else if owner > 0 {
			start := state.TargetOwnerStart
			if restoring {
				start = state.OwnerStart
			}
			if _, err := daemonctl.BootstrapDesktopForServiceSwitch(identity, owner, ns, strconv.FormatUint(start, 10), state.LogLevel); err != nil {
				return err
			}
		} else if _, err := daemonctl.EnsureHeadless(identity, state.LogLevel); err != nil {
			return err
		}
		probe, err := probeCurrent(ctx, systemd)
		if err != nil || probe.State != daemonctl.ProbeReachable {
			return errors.Join(daemonctl.ErrConnectionUnavailable, err)
		}
		expected := launchcontract.ModeHeadless
		if systemd {
			expected = launchcontract.ModeSystemd
		} else if owner > 0 {
			expected = launchcontract.ModeDesktop
		}
		if !daemonctl.MatchesMode(probe.Status, expected, owner) {
			return daemonctl.ErrModeConflict
		}
		if state.ConfigurationID != "" && time.Now().Before(state.Expires) {
			peer, err := daemonctl.Connect(ctx, identity, probe.Info)
			if err != nil {
				return err
			}
			err = errors.Join(callServiceIPC(ctx, peer, contract.MethodUpdateResume, contract.UpdateResumePayload{
				OperationID: state.ID, ConfigurationID: state.ConfigurationID,
			}, nil), peer.Close())
			if err != nil {
				return err
			}
		}
		confirmed, err := probeCurrent(ctx, systemd)
		if err != nil || confirmed.State != daemonctl.ProbeReachable || confirmed.Info.PID != probe.Info.PID || confirmed.Info.Token != probe.Info.Token {
			return errors.Join(daemonctl.ErrConnectionUnavailable, err)
		}
		return nil
	}
	takeover := action == "takeover" || action == "register"
	restore := func(ctx context.Context) (restoreErr error) {
		logger.Info("开始恢复原后台管理模式", "event", "service_switch_recovery_started")
		defer func() {
			if restoreErr != nil {
				logger.Warn("原后台管理模式恢复未完成", "event", "service_switch_recovery_failed", "reason_code", "recovery_required")
			} else {
				logger.Info("原后台管理模式恢复已结束", "event", "service_switch_recovery_finished")
			}
		}()
		_, current, err := registration.Lookup()
		if err != nil {
			return err
		}
		observed, err := probeCurrent(ctx, current)
		if err != nil {
			return err
		}
		if !current && observed.State == daemonctl.ProbeReachable && observed.Info.PID == state.RuntimePID {
			peer, err := daemonctl.Connect(ctx, identity, observed.Info)
			if err != nil {
				return err
			}
			// If interruption happened before Commit, release the source's
			// preparation before requesting its normal stop.
			_ = callServiceIPC(ctx, peer, contract.MethodUpdateAbort, contract.UpdateOperationPayload{OperationID: state.ID}, nil)
			_ = peer.Close()
		}
		originalWasSystemd := state.Mode == string(launchcontract.ModeSystemd)
		if state.RuntimePID == 0 && current == originalWasSystemd && observed.State != daemonctl.ProbeStopped {
			return daemonctl.ErrModeConflict
		}
		if err := stop(ctx, current, observed); err != nil {
			return err
		}
		if current != originalWasSystemd {
			change := "unregister"
			if originalWasSystemd {
				change = "register"
			}
			if _, err := service(ctx, change); err != nil {
				return err
			}
		}
		if originalWasSystemd && state.Enabled {
			if _, err := service(ctx, "enable"); err != nil {
				return err
			}
		}
		if state.RuntimePID == 0 {
			return finish(ctx, nil)
		}
		originalOwner := state.OwnerPID
		if originalOwner != 0 {
			alive, err := linuxproc.GenerationRunning(originalOwner, strconv.FormatUint(state.OwnerStart, 10))
			if err != nil {
				return err
			}
			if !alive {
				// Do not resurrect a desktop process after its owner has left.
				return finish(ctx, nil)
			}
		}
		if err := launchTarget(ctx, originalWasSystemd, originalOwner, state, true); err != nil {
			return err
		}
		return finish(ctx, nil)
	}
	result := func(err error) (userservice.ServiceState, error) {
		statusCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		actual, statusErr := service(statusCtx, "status")
		return actual, errors.Join(err, statusErr)
	}
	if pending {
		if action != "recover" {
			return before, userservice.ErrServiceRecovery
		}
		return result(restore(ctx))
	}
	if action == "recover" || takeover == before.Registered {
		if takeover {
			state.LoginIntent, state.LoginRoot = login.intent, login.desktop.Root
			return result(syncLogin(ctx, state, &login.original))
		}
		return before, nil
	}
	changeRegistration := func(ctx context.Context) error {
		phase = "change_registration"
		logger.Debug("修改后台服务登记", "event", "service_switch_phase", "phase", phase)
		action := "unregister"
		if takeover {
			action = "register"
		}
		_, err := service(ctx, action)
		return err
	}
	complete := func(err error) (userservice.ServiceState, error) {
		if err == nil {
			return result(nil)
		}
		if _, pending, readErr := userservice.PendingServiceSwitch(); !pending || readErr != nil {
			return result(errors.Join(err, readErr))
		}
		logger.Debug("切换进入恢复流程", "event", "service_switch_failure", "phase", phase)
		// A failed restoration leaves the record for explicit recovery.
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		return result(errors.Join(err, restore(restoreCtx)))
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return before, err
	}
	id := hex.EncodeToString(idBytes)
	state = userservice.ServiceSwitch{
		ID: id, Layout: layout, Enabled: before.Enabled, LogLevel: before.ConfiguredLogLevel,
		LoginIntent: login.intent, LoginRoot: login.desktop.Root,
		Expires: time.Now().Add(15 * time.Minute).UTC(),
	}
	if action == "unregister" {
		// Administrative removal also works for an owned systemd service
		// whose daemon IPC is unavailable. systemd supplies the running PID.
		state.Mode = string(launchcontract.ModeSystemd)
		state.RuntimePID = before.MainPID
		if err := lease.Save(ctx, state); err != nil {
			return before, err
		}
		if err := changeRegistration(ctx); err != nil {
			return complete(err)
		}
		return complete(finish(ctx, &login.original))
	}
	observed, err := probeCurrent(ctx, before.Registered)
	if err != nil {
		return before, err
	}
	if action == "register" && observed.State != daemonctl.ProbeStopped {
		return before, daemonctl.ErrModeConflict
	}
	if observed.State == daemonctl.ProbeStopped {
		if before.Running {
			return before, daemonctl.ErrModeConflict
		}
		state.Mode = string(launchcontract.ModeHeadless)
		if before.Registered {
			state.Mode = string(launchcontract.ModeSystemd)
		}
		if err := lease.Save(ctx, state); err != nil {
			return before, err
		}
		if err := changeRegistration(ctx); err != nil {
			return complete(err)
		}
		return complete(finish(ctx, &login.original))
	}
	if observed.State != daemonctl.ProbeReachable {
		return before, daemonctl.ErrModeConflict
	}
	proc, err := linuxproc.Observe(observed.Info.PID)
	if err != nil {
		return before, err
	}
	defer proc.Close()
	if proc.Executable != filepath.Join(layout.ExecutableDirectory, "sidraviad") {
		return before, daemonctl.ErrModeConflict
	}
	peer, err := daemonctl.Connect(ctx, identity, observed.Info)
	if err != nil {
		return before, err
	}
	defer peer.Close()
	var intent maintenance.View
	interactive := false
	err = callServiceIPC(ctx, peer, contract.MethodUpdatePrepare, contract.UpdatePreparePayload{
		OperationID: id, CoordinatorPID: uint32(os.Getpid()), Interactive: &interactive,
		ServiceSwitch: true, InterruptOneShot: interruptOneShot,
	}, &intent)
	if err != nil {
		return before, err
	}
	operation := contract.UpdateOperationPayload{OperationID: id}
	prepared := true
	defer func() {
		if prepared {
			abort, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_ = callServiceIPC(abort, peer, contract.MethodUpdateAbort, operation, nil)
		}
	}()
	state.Mode = observed.Status.Mode
	if !before.Registered && observed.Status.LogLevel != "" {
		state.LogLevel = observed.Status.LogLevel
	}
	state.ConfigurationID = intent.Intent.ConfigurationID
	state.RuntimePID = observed.Info.PID
	if owner != 0 {
		targetOwner, err := linuxproc.Observe(owner)
		if err != nil {
			return before, err
		}
		state.TargetOwnerPID = owner
		state.TargetOwnerStart, err = strconv.ParseUint(targetOwner.Start, 10, 64)
		_ = targetOwner.Close()
		if err != nil {
			return before, err
		}
	}
	if observed.Status.DesktopOwnerPID != nil {
		state.OwnerPID = *observed.Status.DesktopOwnerPID
		ownerProc, err := linuxproc.Observe(state.OwnerPID)
		if err != nil {
			return before, err
		}
		state.OwnerStart, err = strconv.ParseUint(ownerProc.Start, 10, 64)
		_ = ownerProc.Close()
		if err != nil {
			return before, err
		}
	}
	if intent.Phase != "prepared" || intent.OperationID != id {
		return before, daemonctl.ErrModeConflict
	}
	if err := lease.Save(ctx, state); err != nil {
		return before, err
	}
	perform := func() error {
		headless := observed.Status.Mode == string(launchcontract.ModeHeadless)
		phase = "stop_source"
		logger.Debug("停止原后台", "event", "service_switch_phase", "phase", phase, "daemon_pid", observed.Info.PID)
		if !before.Registered {
			err := callServiceIPC(ctx, peer, contract.MethodUpdateCommit, operation, nil)
			if err != nil && !headless {
				return err
			}
			prepared = false
			if headless {
				// Headless UpdateCommit already schedules the daemon's normal
				// shutdown. A second connection can race its closed listener.
				wait, cancel := context.WithTimeout(ctx, 17*time.Second)
				defer cancel()
				if waitErr := proc.Wait(wait); waitErr != nil {
					return errors.Join(err, waitErr)
				}
			}
		}
		if !headless {
			if err := stop(ctx, before.Registered, observed); err != nil {
				return err
			}
		}
		prepared = false
		if err := changeRegistration(ctx); err != nil {
			return err
		}
		phase = "confirm_target"
		logger.Debug("启动并确认切换后的后台", "event", "service_switch_phase", "phase", phase)
		if err := launchTarget(ctx, takeover, owner, state, false); err != nil {
			return err
		}
		phase = "commit_login_startup"
		return finish(ctx, &login.original)
	}
	return complete(perform())
}

func callServiceIPC(ctx context.Context, client daemonctl.Client, method string, value, result any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	response, err := client.Call(ctx, method, data)
	if err != nil {
		return err
	}
	if !response.OK {
		if response.Error != nil {
			return errors.New(response.Error.Code)
		}
		return daemonctl.ErrConnectionUnavailable
	}
	if result != nil {
		return json.Unmarshal(response.Result, result)
	}
	return nil
}
