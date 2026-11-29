//go:build windows

package shellintegration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/msi"
	"sidravia/internal/process/winproc"
)

const uninstallRecordLimit = 256 << 10

type uninstallPathState struct {
	Text      string        `json:"text"`
	Kind      uint32        `json:"kind"`
	Exists    bool          `json:"exists"`
	Ownership pathOwnership `json:"ownership"`
}

func (state uninstallPathState) path() pathValue {
	return pathValue{text: state.Text, kind: state.Kind, exists: state.Exists}
}

type uninstallIntegrations struct {
	Generation string              `json:"generation"`
	Path       *uninstallPathState `json:"path,omitempty"`
	TaskXML    string              `json:"taskXml,omitempty"`
}

func captureUninstallPath(store pathStore, directory string) (*uninstallPathState, error) {
	owned, err := store.ownership(directory)
	if err != nil || owned == pathUnowned {
		return nil, err
	}
	current, err := store.read()
	if err != nil {
		return nil, err
	}
	return &uninstallPathState{Text: current.text, Kind: current.kind, Exists: current.exists, Ownership: owned}, nil
}

// changeUninstallPath only swaps the exact before/after values prepared by this
// uninstall. A concurrent user edit takes precedence over the rollback.
func changeUninstallPath(store pathStore, directory string, saved *uninstallPathState, restore bool) (bool, error) {
	if saved == nil {
		return false, nil
	}
	if saved.Ownership != pathCreated && saved.Ownership != pathAppended {
		return false, errors.New("invalid MSI PATH ownership snapshot")
	}
	before, after := saved.path(), withoutOwnedPath(saved.path(), directory, saved.Ownership)
	old, next := saved.Ownership, pathUnowned
	if restore {
		before, after, old, next = after, before, next, old
	}
	current, readErr := store.read()
	owned, ownerErr := store.ownership(directory)
	if err := errors.Join(readErr, ownerErr); err != nil {
		return false, err
	}
	if current == after && owned == next {
		return false, nil
	}
	if current != before || owned != old {
		return false, errPathChanged
	}
	if err := store.replace(directory, before, after, old, next); err != nil {
		return false, err
	}
	return before != after, nil
}

func runMSIIntegration(directory, productCode string, operation Operation) (result Result, resultErr error) {
	result = Result{Version: 1, Directory: directory, Code: "ok", OK: true}
	fail := func(code string, err error) (Result, error) {
		result.OK, result.Code = false, code
		return result, &Failure{Code: code, Cause: err}
	}
	currentUser, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err == nil && (!msi.ValidProductCode(productCode) || !strings.EqualFold(directory, filepath.Join(currentUser, "Programs", "Sidravia"))) {
		err = errors.New("uninstall action does not belong to this user's install")
	}
	if err == nil {
		err = winproc.CheckPlainPath(directory)
	}
	if err != nil {
		return fail("msi_uninstall_scope_invalid", err)
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return fail("msi_uninstall_snapshot_failed", err)
	}
	restore := operation == RestoreMSIIntegration
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, writeUninstallDiagnostic(store, restore, result.Code))
		}
	}()
	// RemoveFile owns the normal journal cleanup. MSI restores the file before
	// running our earlier rollback action if that removal was itself undone.
	record := filepath.Join(directory, "uninstall-state", productCode+".json")
	recordStatus := winproc.CheckPlainPath(record)
	if recordStatus != nil && !errors.Is(recordStatus, os.ErrNotExist) {
		return fail("msi_uninstall_snapshot_failed", recordStatus)
	}
	if restore && errors.Is(recordStatus, os.ErrNotExist) {
		return result, nil
	}
	generation, err := msi.Generation(msi.Product{Code: productCode})
	if err != nil {
		return fail("msi_uninstall_scope_invalid", err)
	}
	ctx := context.Background()
	pathStore := registryPath{}
	var data uninstallIntegrations
	if restore {
		payload, found, err := store.Read(ctx, record, uninstallRecordLimit)
		if err != nil {
			return fail("msi_uninstall_snapshot_failed", err)
		}
		if !found {
			return result, nil // the forward action did not reach its snapshot
		}
		if err = jsondoc.DecodeStrict(payload, &data); err != nil || data.Generation != generation {
			return fail("msi_uninstall_snapshot_failed", errors.Join(err, errors.New("snapshot is not for this installed instance")))
		}
	} else {
		// An older interrupted rollback must be resolved before it is safe to
		// replace the only snapshot of the previously installed state.
		if recordStatus == nil {
			return fail("msi_uninstall_snapshot_exists", errors.New("previous uninstall snapshot was not resolved"))
		}
		data.Generation = generation
		data.Path, err = captureUninstallPath(pathStore, directory)
		if err != nil {
			return fail("path_read_failed", err)
		}
		captured, xml, err := callTask(directory, captureMSITask, "")
		if err != nil {
			return fail(captured.Code, err)
		}
		data.TaskXML = xml
		if data.Path == nil && data.TaskXML == "" {
			return result, nil
		}
		payload, err := json.Marshal(data)
		if err == nil {
			err = store.ReplaceSensitive(ctx, record, payload, uninstallRecordLimit, false)
		}
		if err != nil {
			return fail("msi_uninstall_snapshot_failed", err)
		}
	}
	changed, pathErr := changeUninstallPath(pathStore, directory, data.Path, restore)
	result.Changed = changed
	if changed {
		if err := pathStore.notify(); err != nil {
			result.Warning = "environment_notification_failed"
		}
	}
	var taskErr error
	if data.TaskXML != "" && (restore || pathErr == nil) {
		action := removeMSITask
		if restore {
			action = restoreMSITask
		}
		var task Result
		task, _, taskErr = callTask(directory, action, data.TaskXML)
		result.Autostart = task.Autostart
		result.Changed = result.Changed || task.Changed
	}
	if pathErr != nil {
		return fail("path_write_failed", errors.Join(pathErr, taskErr))
	}
	if taskErr != nil {
		return fail(Code(taskErr), taskErr)
	}
	if restore {
		if err := os.Remove(record); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail("msi_uninstall_snapshot_failed", err)
		}
	}
	return result, nil
}

// Keep only a stable failure classification outside the package. The rollback
// snapshot can contain a user's PATH and task definition and isn't a log.
func writeUninstallDiagnostic(store *securefile.SecureStore, restore bool, code string) error {
	directory, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	name := "msi-uninstall-error.json"
	if restore {
		name = "msi-uninstall-rollback-error.json"
	}
	payload, err := json.Marshal(struct {
		Code string `json:"code"`
	}{code})
	if err != nil {
		return err
	}
	return store.Replace(context.Background(), filepath.Join(directory, name), payload)
}
