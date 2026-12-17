package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/startgate"
)

func requestInteractiveOperator(action, expectedSID string) int {
	if !inInteractiveSession() {
		return 1
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Never recurse if the shell failed to elevate the child.
		if expectedSID != "" {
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
		return elevateOperator(path, action, sid)
	}
	return runInteractiveOperator(action, expectedSID, currentOperatorTarget, confirmOperator, applyOperator)
}

func installedOperatorManager(action string) (string, bool) {
	identity, err := daemonctl.NewIdentity(ProductVersion, BuildID)
	if err != nil {
		return "", false
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		return "", false
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := management.RunService(ctx, identity, servicecommand.Request{Action: "status"})
	if err != nil || result.State.OperatorAction != action || result.State.Running || !filepath.IsAbs(result.State.Directory) {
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

func elevateOperator(path, action, sid string) int {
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
	info.parameters, err = windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{"service", "operator", action, "--interactive-self", sid}))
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
	if state, err := windows.WaitForSingleObject(info.process, windows.INFINITE); err != nil || state != windows.WAIT_OBJECT_0 {
		return 1
	}
	var exit uint32
	if windows.GetExitCodeProcess(info.process, &exit) != nil || (exit != 0 && exit != 3) {
		return 1
	}
	return int(exit)
}
