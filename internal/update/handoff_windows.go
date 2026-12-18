//go:build windows

package update

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/process/winproc"
)

func cancelUpdateWorker(child *exec.Cmd) error {
	stopErr := child.Process.Kill()
	var waitResult uint32
	var waitErr error
	handleErr := child.Process.WithHandle(func(handle uintptr) {
		waitResult, waitErr = windows.WaitForSingleObject(windows.Handle(handle), 2000)
	})
	if handleErr != nil || waitErr != nil || waitResult != windows.WAIT_OBJECT_0 {
		return errors.Join(errOperation, stopErr, handleErr, waitErr, child.Process.Release())
	}
	// A process which had already exited can return access denied from Kill.
	// The signaled handle establishes exit independently of that result.
	var exit *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exit) {
		return errors.Join(err, child.Process.Release())
	}
	return nil
}

func createUpdateEvent(name string) (windows.Handle, error) {
	value, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateEvent(nil, 1, 0, value)
	if err != nil {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
		return 0, err
	}
	return handle, nil
}

func waitUpdateDecision(ctx context.Context, proceed, abort windows.Handle) (bool, error) {
	handles := []windows.Handle{abort, proceed}
	for ctx.Err() == nil {
		result, err := windows.WaitForMultipleObjects(handles, false, 100)
		if err != nil {
			return false, err
		}
		switch result {
		case windows.WAIT_OBJECT_0:
			return false, nil
		case windows.WAIT_OBJECT_0 + 1:
			return true, nil
		}
	}
	return false, ctx.Err()
}

func ownsInstalledProcess(process, self *winproc.Process, installation layout.Layout, name string) bool {
	return process.SID == self.SID && process.Integrity == self.Integrity &&
		strings.EqualFold(process.Path, filepath.Join(installation.ExecutableDirectory, name))
}

func quiesceInstallation(ctx context.Context, installation layout.Layout, identity daemonctl.Identity, self *winproc.Process, operation string, expected daemonctl.ProbeResult, guiCaller bool, beforeCommit func(maintenance.Intent) error) error {
	namespace, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return err
	}
	probe, err := daemonctl.ProbeApplication(ctx, identity, namespace)
	if err != nil {
		return err
	}
	if expected.State != probe.State || expected.Info.PID != probe.Info.PID || expected.Info.Token != probe.Info.Token {
		return errOperation
	}
	// The ready MSI worker holds the installation gate. An independent GUI
	// has no desktop owner recorded by the daemon and cannot acknowledge exit.
	if probe.State == daemonctl.ProbeStopped || (probe.Status != nil && probe.Status.Mode == "headless") {
		running, err := winproc.ImageRunning(filepath.Join(installation.ExecutableDirectory, "Sidravia.exe"))
		if err != nil {
			return err
		}
		if running {
			return errGUIStillOpen
		}
	}
	if probe.State == daemonctl.ProbeStopped {
		return nil
	}
	if probe.State != daemonctl.ProbeReachable || probe.Status == nil {
		return errOperation
	}
	daemon, err := winproc.Observe(uint32(probe.Info.PID))
	if err != nil {
		return err
	}
	defer daemon.Close()
	if !ownsInstalledProcess(daemon, self, installation, "sidraviad.exe") {
		return winproc.ErrPeer
	}
	var gui *winproc.Process
	if probe.Status.Mode == "desktop" {
		if probe.Status.DesktopOwnerPID == nil {
			return winproc.ErrPeer
		}
		gui, err = winproc.Observe(uint32(*probe.Status.DesktopOwnerPID))
		if err != nil {
			return err
		}
		defer gui.Close()
		if !ownsInstalledProcess(gui, self, installation, "Sidravia.exe") {
			return winproc.ErrPeer
		}
	}
	client, err := daemonctl.Connect(ctx, identity, probe.Info)
	if err != nil {
		return err
	}
	defer client.Close()
	call := func(ctx context.Context, method string, body any, view *maintenance.View) error {
		request, err := json.Marshal(body)
		if err != nil {
			return err
		}
		response, err := client.Call(ctx, method, request)
		if err != nil {
			return err
		}
		if !response.OK {
			if method == contract.MethodUpdatePrepare && probe.Status.SessionMode == contract.SessionMulti {
				return errAdvancedPreparation
			}
			return errOperation
		}
		if view == nil {
			return nil
		}
		return json.Unmarshal(response.Result, view)
	}
	interactive := true
	payload := contract.UpdateOperationPayload{OperationID: operation}
	var state maintenance.View
	if err := call(ctx, contract.MethodUpdatePrepare, contract.UpdatePreparePayload{
		OperationID: operation, CoordinatorPID: self.PID, Interactive: &interactive,
		ConfirmTemporary: guiCaller && probe.Status.Mode == "headless" && probe.Status.SessionMode != contract.SessionMulti,
	}, &state); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			abort, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = call(abort, contract.MethodUpdateAbort, payload, nil)
		}
	}()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for state.OperationID == operation && state.Phase == "requested" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
			if err := call(ctx, contract.MethodUpdateStatus, struct{}{}, &state); err != nil {
				return err
			}
		}
	}
	if state.OperationID == operation && state.Phase == "rejected" {
		return errPreparationRejected
	}
	if state.OperationID != operation || state.Phase != "prepared" {
		return errOperation
	}
	if _, ok := state.Intent.Configurations(); !ok || state.Intent.Mode != probe.Status.Mode ||
		state.Intent.SessionMode != probe.Status.SessionMode {
		return errOperation
	}
	if err := beforeCommit(state.Intent); err != nil {
		return err
	}
	// The daemon can act on the request even if its response is interrupted.
	committed = true
	if err := call(ctx, contract.MethodUpdateCommit, payload, nil); err != nil {
		return err
	}
	if gui != nil {
		if err := gui.Wait(ctx); err != nil {
			return err
		}
	}
	return daemon.Wait(ctx)
}
