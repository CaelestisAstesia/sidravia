package main

import (
	"context"
	"fmt"
	"os"

	"sidravia/internal/background/winservice"
	"sidravia/internal/daemon"
	"sidravia/internal/installation/layout"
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
		if err := winservice.CheckServiceIdentity(); err != nil {
			return err
		}
		// Validate the service profile before accepting any client. This stage
		// uses only the bundled institution profiles, never user configurations.
		paths, err := layout.ResolveServiceData()
		if err != nil {
			return fmt.Errorf("service profile: %w", err)
		}
		if code := daemon.RunWindowsService(ctx, ProductVersion, BuildID, ready, paths); code != 0 {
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
