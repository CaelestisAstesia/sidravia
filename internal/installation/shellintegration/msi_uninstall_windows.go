//go:build windows

package shellintegration

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"sidravia/internal/process/winproc"
)

// Windows Installer can make its product registration temporarily unavailable
// to a deferred action. Bind cleanup to this token's fixed install directory
// and let each integration operation verify its own registration.
func removeMSIIntegration(directory string) (Result, error) {
	userCache, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err == nil && !strings.EqualFold(directory, filepath.Join(userCache, "Programs", "Sidravia")) {
		err = errors.New("uninstall directory belongs to another installation or user")
	}
	if err == nil {
		err = winproc.CheckPlainPath(directory)
	}
	if err != nil {
		return Result{Version: 1, Code: "msi_uninstall_scope_invalid"},
			&Failure{Code: "msi_uninstall_scope_invalid", Cause: err}
	}
	path, pathErr := operate(registryPath{}, directory, DisablePath, "")
	task, taskErr := taskOperation(directory, DisableAutostart)
	path.Autostart = task.Autostart
	path.Changed = path.Changed || task.Changed
	if Code(taskErr) == "scheduled_task_conflict" {
		// Leave entries owned by another SID or application intact.
		taskErr = nil
	}
	if pathErr == nil && taskErr != nil {
		path.OK, path.Code = false, Code(taskErr)
	}
	return path, errors.Join(pathErr, taskErr)
}
