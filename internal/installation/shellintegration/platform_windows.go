//go:build windows

package shellintegration

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"sidravia/internal/installation/layout"
)

func (registryPath) notify() error {
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return err
	}
	var result uintptr
	r, _, err := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(name)), 2, 2000, uintptr(unsafe.Pointer(&result)))
	runtime.KeepAlive(name)
	if r == 0 {
		return fmt.Errorf("environment broadcast: %w", err)
	}
	return nil
}

// Run serializes manager integration reads and writes for the current user.
// Other applications do not participate in this lock; a verification mismatch
// reports failure rather than overwriting their later edits with a rollback.
func Run(directory string, operation Operation, confirmation string) (Result, error) {
	return withIntegrationLock(func() (Result, error) { return runLocked(directory, operation, confirmation) })
}

// WithLoginStartupDisabled serializes operator enrollment with current-user
// startup changes. A conflicting task is never removed automatically.
func WithLoginStartupDisabled(directory string, grant func() error) error {
	_, err := withIntegrationLock(func() (Result, error) {
		state, err := taskOperation(directory, Status)
		if err != nil {
			return state, err
		}
		if state.Autostart != "disabled" {
			return state, &Failure{Code: "scheduled_task_conflict"}
		}
		return state, grant()
	})
	return err
}

func withIntegrationLock(run func() (Result, error)) (Result, error) {
	if err := ensureManagerJob(); err != nil {
		return Result{Version: 1, Code: "integration_process_boundary_failed", Capabilities: []string{}}, &Failure{Code: "integration_process_boundary_failed", Cause: err}
	}
	// Windows mutex ownership belongs to an OS thread, not a goroutine.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	fail := func(err error) (Result, error) {
		return Result{Version: 1, Code: "integration_lock_failed", Capabilities: []string{"user_path"}}, &Failure{Code: "integration_lock_failed", Cause: err}
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fail(err)
	}
	name, err := windows.UTF16PtrFromString("Global\\SidraviaManager-" + user.User.Sid.String())
	if err != nil {
		return fail(err)
	}
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return fail(err)
	}
	defer windows.CloseHandle(mutex)
	wait, err := windows.WaitForSingleObject(mutex, 10000)
	if err != nil {
		return fail(err)
	}
	if wait != windows.WAIT_OBJECT_0 && wait != windows.WAIT_ABANDONED {
		return fail(errors.New("integration lock timed out"))
	}
	defer windows.ReleaseMutex(mutex)
	return run()
}

func runLocked(directory string, operation Operation, confirmation string) (Result, error) {
	if operation == RemoveMSIIntegration || operation == RemoveSystemTask {
		return removeMSIIntegration(confirmation, operation == RemoveSystemTask)
	}
	facts, err := layout.Inspect(directory)
	if err != nil {
		return Result{Version: 1, Directory: directory}, &Failure{Code: layout.ErrorCode(err), Cause: err}
	}
	system := facts.Package == "msi" && facts.CommandOwner == "system"
	active, err := facts.UsesMachineService()
	if err != nil {
		return Result{Version: 1}, &Failure{Code: "service_conflict", Cause: err}
	}
	if active && (operation == StartDaemon || operation == StartGUI) {
		return Result{Version: 1}, &Failure{Code: "service_conflict"}
	}
	gui, guiErr := os.Stat(filepath.Join(directory, "Sidravia.exe"))
	guiAvailable := guiErr == nil && gui.Mode().IsRegular()
	var result Result
	pathChange := operation == EnablePath || operation == DisablePath || operation == RemoveUnownedPath
	if system && pathChange {
		return Result{Version: 1}, &Failure{Code: "unsupported"}
	}
	if pathChange || (!system && operation == Status) {
		result, err = operate(registryPath{}, directory, operation, confirmation)
		if err == nil && operation == Status {
			state, taskErr := taskOperation(directory, Status)
			result.Autostart = state.Autostart
			if taskErr != nil {
				result.OK = false
				result.Code = Code(taskErr)
				err = taskErr
			}
		}
	} else {
		result, err = taskOperation(directory, operation)
	}
	result.Capabilities = []string{"user_path", "user_autostart"}
	if system {
		result.Capabilities = []string{"user_autostart"}
	}
	result.Installation = &facts
	if result.OK {
		result.ManagementMode = "application"
		if active {
			result.ManagementMode = "windows_service"
		}
		result.DaemonAutostartSupported = !active
	}
	result.GUIAvailable = guiAvailable
	return result, err
}
