package main

import (
	"fmt"
	"os"
	"strings"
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

func confirmOperator(target operatorTarget) (bool, error) {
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
	var question string
	switch target.Action {
	case "grant":
		question = "允许以下管理员账户管理 Sidravia 系统服务吗？\n授权后，该账户无需再次提升权限即可启停服务、管理认证配置和连接。"
	case "revoke":
		question = "撤销以下账户对 Sidravia 系统服务的管理权限吗？\n撤销后，该账户需要重新授权才能管理服务、认证配置和连接。"
	default:
		return false, windows.ERROR_INVALID_PARAMETER
	}
	body, err := windows.UTF16PtrFromString(fmt.Sprintf("%s\n\n账户：%s\\%s\nSID：%s\n版本：%s\n产品代码：%s\n服务程序：%s", question, domain, name, target.SID, target.Version, target.Product, target.Executable))
	if err != nil {
		return false, err
	}
	title, err := windows.UTF16PtrFromString("Sidravia 系统服务授权")
	if err != nil {
		return false, err
	}
	const idYes = 6
	answer, err := windows.MessageBox(0, body, title, windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND)
	return answer == idYes, err
}
