//go:build windows

package shellintegration

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/msi"
	"sidravia/internal/process/winproc"
)

type msiUninstallOutcome struct {
	FinishedAt  time.Time `json:"finishedAt"`
	ProductCode string    `json:"productCode"`
	Code        string    `json:"code"`
	Path        string    `json:"path,omitempty"`
	Autostart   string    `json:"autostart,omitempty"`
}

// The commit action executes a temporary copy of manager after removing the
// installed copy. Derive the fixed root from the action's impersonated user.
func removeMSIIntegration(productCode string, system bool) (Result, error) {
	product, err := windows.GUIDFromString(productCode)
	if err != nil || product == (windows.GUID{}) || product.String() != productCode {
		return Result{Version: 1}, &Failure{Code: "msi_uninstall_scope_invalid", Cause: errors.New("invalid ProductCode")}
	}
	if system {
		root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
		if err != nil {
			return Result{Version: 1}, err
		}
		return cleanupCommittedMSIIntegration(filepath.Join(root, "Sidravia"), productCode, msi.PerMachine, &msiUninstallOutcome{})
	}
	userCache, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return Result{Version: 1}, &Failure{Code: "msi_uninstall_scope_invalid", Cause: err}
	}
	directory := filepath.Join(userCache, "Programs", "Sidravia")
	outcome := msiUninstallOutcome{ProductCode: productCode}
	result, err := cleanupCommittedMSIIntegration(directory, productCode, msi.PerUser, &outcome)
	outcome.FinishedAt = time.Now().UTC()
	outcome.Code = result.Code
	if err != nil {
		outcome.Code = Code(err)
	}
	if writeErr := writeMSIUninstallOutcome(userCache, outcome); writeErr != nil {
		return result, &Failure{Code: "msi_uninstall_receipt_failed", Cause: errors.Join(err, writeErr)}
	}
	return result, err
}

func cleanupCommittedMSIIntegration(directory, productCode string, scope msi.Scope, outcome *msiUninstallOutcome) (Result, error) {
	result := Result{Version: 1, Directory: directory, Capabilities: []string{"user_path", "user_autostart"}}
	// MSI may already have removed the directory. Reject reparse points in
	// the remaining path before comparing or changing current-user ownership.
	for parent := directory; ; parent = filepath.Dir(parent) {
		err := winproc.CheckPlainPath(parent)
		if err == nil {
			break
		}
		if (!errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND)) ||
			parent == filepath.Dir(parent) {
			return result, &Failure{Code: "msi_uninstall_scope_invalid", Cause: err}
		}
	}
	products, err := scope.Inventory(directory)
	if err != nil {
		return result, &Failure{Code: "msi_uninstall_registration_uncertain", Cause: err}
	}
	if _, removing := products[productCode]; removing {
		return result, &Failure{Code: "msi_uninstall_registration_uncertain", Cause: errors.New("uninstall registration is still present")}
	}
	if len(products) != 0 {
		result.OK, result.Code = true, "msi_user_integration_retained"
		return result, nil
	}

	if scope == msi.PerMachine {
		return taskOperation(directory, DisableAutostart)
	}
	path, pathErr := operate(registryPath{}, directory, DisablePath, "")
	task, taskErr := taskOperation(directory, DisableAutostart)
	outcome.Path = path.Code
	if pathErr == nil && path.Warning != "" {
		outcome.Path = path.Warning
	}
	outcome.Autostart = task.Code
	if Code(taskErr) == "scheduled_task_conflict" {
		// Leave entries owned by another SID or application intact. Report
		// the guarded skip separately from a failure removing an owned task.
		taskErr = nil
	}
	result.OK, result.Code = pathErr == nil && taskErr == nil, "ok"
	result.Warning = path.Warning
	result.PathEnabled = path.PathEnabled
	result.Autostart = task.Autostart
	result.Changed = path.Changed || task.Changed
	return result, errors.Join(pathErr, taskErr)
}

func writeMSIUninstallOutcome(userCache string, outcome msiUninstallOutcome) error {
	data, err := json.Marshal(outcome)
	if err != nil {
		return err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	dir := filepath.Join(userCache, "Sidravia", "maintenance", "msi")
	if err := securefile.EnsurePlainDirectory(dir); err != nil {
		return err
	}
	return store.Replace(context.Background(), filepath.Join(dir, "uninstall.json"), data)
}
