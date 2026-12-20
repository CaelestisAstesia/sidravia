package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"sidravia"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/installation/userservice"
	"sidravia/internal/process/winproc"
)

func requestInteractiveOperator(action string, initiator []string) int {
	if !inInteractiveSession() {
		return 1
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Never recurse if the shell failed to elevate the child.
		if initiator != nil {
			return 1
		}
		sid, err := winservice.EligibleOperatorSID()
		if err != nil || sid == "" {
			return 1
		}
		path, ok := installedOperatorManager(action)
		if !ok {
			return 1
		}
		return elevateOperator(path, action)
	}
	var owner *winproc.Process
	var expectedSID string
	if initiator != nil {
		owner = operatorInitiator(initiator)
		if owner == nil {
			return 1
		}
		defer owner.Close()
		expectedSID = owner.SID
	}
	// The caller owns the request until the last admission check. Once
	// admitted, let the operator transaction finish or roll back.
	deadline := time.Now().Add(4 * time.Minute)
	active := func() bool { return time.Now().Before(deadline) && (owner == nil || owner.Running()) }
	return runInteractiveOperator(action, expectedSID, currentOperatorTarget, func(target operatorTarget) (bool, error) {
		return confirmOperator(target, active)
	}, func(target operatorTarget) error {
		if !active() {
			return windows.ERROR_CANCELLED
		}
		return applyOperator(target)
	})
}

func operatorActionAvailable(action string, state userservice.ServiceState) bool {
	if !state.Supported || !state.RegistrationKnown || state.Running {
		return false
	}
	if action == "grant" && state.OperatorAction == "install" {
		return !state.Registered && !state.Enabled
	}
	if startupAction(action) {
		return state.Registered && state.StartupAction == action && state.Enabled != (action == "automatic")
	}
	return validOperatorAction(action) && state.OperatorAction == action && !state.Enabled
}

func installedOperatorManager(action string) (string, bool) {
	identity, err := daemonctl.NewIdentity(sidravia.ProductVersion, BuildID)
	if err != nil {
		return "", false
	}
	if err := startgate.CheckRun(); err != nil {
		return "", false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := management.RunService(ctx, identity, servicecommand.Request{Action: "status"})
	if err != nil || !operatorActionAvailable(action, result.State) || !filepath.IsAbs(result.State.Directory) {
		return "", false
	}
	path := filepath.Join(result.State.Directory, "sidraviamanager.exe")
	self, err := os.Executable()
	return path, err == nil && strings.EqualFold(self, path)
}

// SHELLEXECUTEINFOW. ShellExecuteW cannot hand back a process handle, which
// is needed to distinguish UAC consent from completion of the actual grant.
type shellExecuteInfo struct {
	size, mask                        uint32
	window                            windows.HWND
	verb, file, parameters, directory *uint16
	show                              int32
	instance, idList                  uintptr
	class                             *uint16
	classKey                          uintptr
	hotKey                            uint32
	icon                              uintptr
	process                           windows.Handle
}

func elevateOperator(path, action string) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) { // S_FALSE
		return 1
	}
	defer windows.CoUninitialize()
	const (
		noCloseProcess = 0x40
		noAsync        = 0x100
		noUI           = 0x400
	)
	info := shellExecuteInfo{mask: noCloseProcess | noAsync | noUI, show: windows.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	var err error
	info.verb, err = windows.UTF16PtrFromString("runas")
	if err != nil {
		return 1
	}
	info.file, err = windows.UTF16PtrFromString(path)
	if err != nil {
		return 1
	}
	info.directory, err = windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return 1
	}
	created, err := winproc.CreationTime(windows.CurrentProcess())
	if err != nil {
		return 1
	}
	info.parameters, err = windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{"service", "operator", action, "--interactive-self", strconv.Itoa(os.Getpid()), strconv.FormatUint(created, 10)}))
	if err != nil {
		return 1
	}
	execute := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	if err := execute.Find(); err != nil {
		return 1
	}
	ok, _, err := execute.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(info)
	if ok == 0 {
		if err == windows.ERROR_CANCELLED {
			return 3
		}
		return 1
	}
	if info.process == 0 {
		return 1
	}
	defer windows.CloseHandle(info.process)
	if state, err := windows.WaitForSingleObject(info.process, uint32((5*time.Minute)/time.Millisecond)); err != nil || state != windows.WAIT_OBJECT_0 {
		return 1
	}
	var exit uint32
	if windows.GetExitCodeProcess(info.process, &exit) != nil || (exit != 0 && exit != 3) {
		return 1
	}
	return int(exit)
}

// Read the initiating account from the original filtered manager itself.
// Keep this same process handle until authorization completes.
func operatorInitiator(args []string) *winproc.Process {
	pid, err := strconv.ParseUint(args[0], 10, 32)
	if err != nil || pid == 0 {
		return nil
	}
	created, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || created == 0 {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	owner, err := winproc.Observe(uint32(pid))
	if err != nil {
		return nil
	}
	if owner.Created != created || owner.SID == "" || !strings.EqualFold(owner.Path, self) || !owner.Running() {
		owner.Close()
		return nil
	}
	return owner
}
