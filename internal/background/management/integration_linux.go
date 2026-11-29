//go:build linux

package management

import (
	"context"
	"os"

	"sidravia/internal/background/launch"
	"sidravia/internal/background/serviceswitch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/startgate"
	"sidravia/internal/installation/userservice"
)

func RunIntegration(ctx context.Context, directory string, action shellintegration.Operation, _ string) (shellintegration.Result, error) {
	if action == shellintegration.RemoveMSIIntegration || action == shellintegration.RestoreMSIIntegration {
		return shellintegration.Run(directory, action, "")
	}
	release, err := startgate.AcquireRun()
	if err != nil {
		code := productlayout.Diagnostic(err)
		if code == "" {
			code = "installation_busy"
		}
		return shellintegration.Result{Version: 1, Capabilities: []string{}},
			&shellintegration.Failure{Code: code, Cause: err}
	}
	defer release()

	if action == shellintegration.LayoutStatus {
		return installationStatus(directory)
	}

	r := shellintegration.Result{
		Version: 1, Directory: directory, Code: "ok",
		Capabilities: []string{"user_autostart"},
	}
	fail := func(err error) (shellintegration.Result, error) {
		r.Code = shellintegration.Code(err)
		return r, err
	}
	ns, err := productlayout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return fail(err)
	}
	layout, facts, err := productlayout.ResolveTargetInstallation(directory, ns)
	if err != nil {
		if code := productlayout.Diagnostic(err); code != "" {
			err = &shellintegration.Failure{Code: code, Cause: err}
		}
		return fail(err)
	}
	r.Installation = &facts
	startup, err := shellintegration.NewDesktopStartup(layout)
	if err != nil {
		return fail(err)
	}
	r.GUIAvailable = startup.Available(shellintegration.StartupGUI)
	r.DaemonAutostartSupported = startup.Available(shellintegration.StartupDaemon)
	pathAction := shellintegration.Status
	switch action {
	case shellintegration.EnablePath, shellintegration.DisablePath:
		pathAction = action
	}
	var pathSupported bool
	r.PathEnabled, pathSupported, r.Changed, r.PathNotice, err = shellintegration.LinuxCommandLinks(layout, pathAction)
	if pathSupported {
		r.Capabilities = append(r.Capabilities, "user_path")
	}
	if err != nil && pathAction != shellintegration.Status {
		return fail(err)
	}
	mode := ""
	switch action {
	case shellintegration.Status, shellintegration.EnablePath, shellintegration.DisablePath:
	case shellintegration.StartGUI:
		mode = shellintegration.StartupGUI
	case shellintegration.StartDaemon:
		mode = shellintegration.StartupDaemon
	case shellintegration.DisableAutostart:
		mode = shellintegration.StartupDisabled
	case shellintegration.ReconcileAutostart:
		mode = "reconcile"
	default:
		return fail(&shellintegration.Failure{Code: "unsupported", Cause: userservice.ErrServiceUnavailable})
	}
	login, err := serviceswitch.LoginStartup(ctx, layout, startup, mode)
	r.Autostart = login.Intent
	r.ManagementMode = login.Management
	r.AutostartNeedsRepair = login.NeedsRepair
	r.Changed = r.Changed || login.Changed
	r.UserService = login.Service
	if err != nil {
		return fail(err)
	}
	r.OK = true
	return r, nil
}
