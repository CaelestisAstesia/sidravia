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
		token := windows.GetCurrentProcessToken()
		user, err := token.GetTokenUser()
		if err != nil {
			return err
		}
		if token.IsElevated() || user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
			return errors.New("SCM service requires a non-elevated account")
		}
		if code := daemon.RunManaged(ctx, ProductVersion, BuildID, ready); code != 0 {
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
