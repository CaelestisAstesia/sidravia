package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/windows"
)

func inInteractiveSession() bool {
	// An elevated token alone is not evidence of an interactive session.
	// Reject service, batch and session-zero launches before showing UI.
	var session uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &session) != nil || session == 0 {
		return false
	}
	interactive, err := windows.CreateWellKnownSid(windows.WinInteractiveSid)
	if err != nil {
		return false
	}
	member, err := windows.Token(0).IsMember(interactive)
	return err == nil && member
}

func confirmOperator(target operatorTarget, active func() bool) (bool, error) {
	sid, err := windows.StringToSid(target.SID)
	if err != nil {
		return false, err
	}
	name, domain, kind, err := sid.LookupAccount("")
	if err != nil || kind != windows.SidTypeUser || name == "" || domain == "" {
		return false, windows.ERROR_ACCESS_DENIED
	}
	// Reject line breaks and directional overrides in identity labels.
	for _, field := range []string{name, domain, target.Executable, target.Version, target.Product} {
		if strings.IndexFunc(field, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return false, windows.ERROR_INVALID_DATA
		}
	}
	caption := "Sidravia 系统服务授权"
	var question string
	switch target.Action {
	case "grant":
		question = "允许以下管理员账户管理 Sidravia 系统服务吗？\n授权后，该账户无需再次提升权限即可启停服务、管理认证配置和连接。"
	case "revoke":
		question = "撤销以下账户对 Sidravia 系统服务的管理权限吗？\n撤销后，该账户需要重新授权才能管理服务、认证配置和连接。"
	case "automatic":
		caption = "Sidravia 系统服务启动方式"
		question = "将 Sidravia 系统服务从手动启动改为自动启动吗？\n下次 Windows 启动时，即使尚未登录，服务也会自动启动。本次服务保持停止。"
	case "manual":
		caption = "Sidravia 系统服务启动方式"
		question = "将 Sidravia 系统服务从自动启动改为手动启动吗？\n服务将不再随 Windows 自动启动。本次服务保持停止。"
	default:
		return false, windows.ERROR_INVALID_PARAMETER
	}
	body, err := windows.UTF16PtrFromString(fmt.Sprintf("%s\n\n账户：%s\\%s\nSID：%s\n版本：%s\n产品代码：%s\n服务程序：%s", question, domain, name, target.SID, target.Version, target.Product, target.Executable))
	if err != nil {
		return false, err
	}
	title, err := windows.UTF16PtrFromString(caption)
	if err != nil {
		return false, err
	}
	if !active() {
		return false, nil
	}
	post := windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
	if err := post.Find(); err != nil {
		return false, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := windows.GetCurrentThreadId()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchOperatorDialog(thread, post, active, stop)
	}()
	const idYes = 6
	answer, err := windows.MessageBox(0, body, title, windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND)
	close(stop)
	<-done
	return answer == idYes && active(), err
}

// MessageBoxW owns a modal message loop. If the requesting manager exits,
// choose No on this thread's own dialog. Repeat if the loss raced creation.
func watchOperatorDialog(thread uint32, post *windows.LazyProc, active func() bool, stop <-chan struct{}) {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	var dismiss uintptr
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if active() {
				continue
			}
			if dismiss == 0 {
				dismiss = windows.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
					var pid uint32
					tid, err := windows.GetWindowThreadProcessId(window, &pid)
					if err == nil && tid == thread && pid == windows.GetCurrentProcessId() {
						const wmCommand, idNo = 0x111, 7
						post.Call(uintptr(window), wmCommand, idNo, 0)
					}
					return 1
				})
			}
			// Enumeration can precede creation of the message box.
			_ = windows.EnumWindows(dismiss, nil)
		}
	}
}
