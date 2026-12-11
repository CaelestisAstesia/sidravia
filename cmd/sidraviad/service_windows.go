package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/winservice"
	"sidravia/internal/daemon"
)

// runWindowsService is the entry used in the SCM service's command line.
// The dispatcher rejects direct invocation outside the SCM.
func runWindowsService(args []string) (int, bool) {
	if len(args) == 0 || args[0] != "--windows-service" {
		return 0, false
	}
	if len(args) != 2 || args[1] == "" {
		return 2, true
	}

	err := winservice.Run(args[1], func(ctx context.Context, ready func()) error {
		if err := checkSCMAccount(windows.GetCurrentProcessToken()); err != nil {
			return err
		}
		if code := daemon.RunWindowsService(ctx, ProductVersion, BuildID, ready); code != 0 {
			return fmt.Errorf("managed daemon exit code: %d", code)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Windows 服务启动或运行失败。")
		return 1, true
	}
	return 0, true
}

// checkSCMAccount checks effective administrator membership. Windows service
// logons can report token elevation even for the low-privilege LocalService.
func checkSCMAccount(token windows.Token) error {
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return err
	}
	privilegedAccount := errors.New("SCM service requires an account without administrator access")
	if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return privilegedAccount
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_ENABLED != 0 && group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return privilegedAccount
		}
	}
	return nil
}
