//go:build windows

package management

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/msi"
	"sidravia/internal/process/winproc"
)

type msiCleanupRequest struct {
	Stamp         string
	Generation    string
	AuthorizedAt  time.Time
	ParentPID     uint32
	ParentCreated uint64
}

type msiCleanupParent struct {
	pid     uint32
	created uint64
}

func msiCleanupPaths(productCode, stamp string) (string, string, error) {
	if !cleanupAccountAvailable() || stamp == "" || len(stamp) > 128 || strings.ContainsAny(stamp, "\x00\r\n\"") {
		return "", "", errCleanupScopeChanged
	}
	product, err := windows.GUIDFromString(productCode)
	if err != nil || product == (windows.GUID{}) || product.String() != productCode {
		return "", "", errCleanupScopeChanged
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(local, "Programs", "Sidravia"), filepath.Join(local, "Sidravia-uninstall"), nil
}

func nativeInstallerParent() (msiCleanupParent, string) {
	parent, err := winproc.ParentPID(uint32(os.Getpid()))
	if err != nil || parent == 0 {
		return msiCleanupParent{}, "cleanup_parent_unavailable"
	}
	image, err := winproc.ExecutablePath(parent)
	// The service can create a process with the interactive user's token
	// without granting that token access to query the service process.
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) && msi.IsInstallerServiceProcess(parent) {
		return msiCleanupParent{pid: parent}, ""
	}
	system, systemErr := windows.GetSystemDirectory()
	if err != nil || systemErr != nil {
		return msiCleanupParent{}, "cleanup_parent_image_unavailable"
	}
	if !strings.EqualFold(image, filepath.Join(system, "msiexec.exe")) {
		return msiCleanupParent{}, "cleanup_parent_is_not_installer"
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parent)
	if err != nil {
		return msiCleanupParent{}, "cleanup_parent_unavailable"
	}
	defer windows.CloseHandle(handle)
	created, err := winproc.CreationTime(handle)
	if err != nil {
		return msiCleanupParent{}, "cleanup_parent_generation_unavailable"
	}
	return msiCleanupParent{pid: parent, created: created}, ""
}

func AuthorizeMSICleanup(ctx context.Context, productCode, stamp string) CleanupResult {
	_, receiptRoot, err := msiCleanupPaths(productCode, stamp)
	if err != nil {
		return cleanupResult("cleanup_identity_failed", false, false)
	}
	parent, code := nativeInstallerParent()
	if code != "" {
		return cleanupResult(code, false, false)
	}
	// Windows Installer can unpublish the product before its deferred
	// actions run. The per-product marker is still present until it runs
	// RemoveRegistryValues. The commit action verifies the final inventory.
	generation, err := msi.Generation(productCode)
	if err != nil {
		return cleanupResult("cleanup_scope_changed", false, false)
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err == nil {
		var data []byte
		data, err = json.Marshal(msiCleanupRequest{Stamp: stamp, Generation: generation, AuthorizedAt: time.Now().UTC(), ParentPID: parent.pid, ParentCreated: parent.created})
		if err == nil {
			err = store.Replace(ctx, filepath.Join(receiptRoot, productCode+".pending"), data)
		}
	}
	if err != nil {
		return cleanupResult("cleanup_authorization_failed", true, false)
	}
	return cleanupResult("cleanup_authorized", true, true)
}

func CleanupRemovedMSI(ctx context.Context, productCode, stamp string) (result CleanupResult) {
	directory, receiptRoot, err := msiCleanupPaths(productCode, stamp)
	if err != nil {
		return cleanupResult("cleanup_identity_failed", false, false)
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return cleanupResult("cleanup_authorization_failed", true, false)
	}
	defer func() {
		data, err := json.Marshal(struct {
			CleanupResult
			FinishedAt  time.Time `json:"finishedAt"`
			ProductCode string    `json:"productCode"`
			Request     string    `json:"request"`
		}{result, time.Now().UTC(), productCode, stamp})
		if err == nil {
			err = store.Replace(ctx, filepath.Join(receiptRoot, productCode+".json"), data)
		}
		if err != nil && result.OK {
			result = cleanupResult("cleanup_receipt_failed", true, false)
		}
	}()
	parent, code := nativeInstallerParent()
	if code != "" {
		return cleanupResult(code, false, false)
	}
	release, err := acquireCleanupLease()
	if err != nil {
		return cleanupLeaseFailure(err)
	}
	defer release()
	products, err := msi.Inventory(directory)
	if err != nil {
		return cleanupResult("cleanup_scope_changed", true, false)
	}
	if len(products) != 0 {
		return cleanupResult("cleanup_installation_retained", true, false)
	}
	requestPath := filepath.Join(receiptRoot, productCode+".pending")
	data, exists, err := store.Read(ctx, requestPath, 4096)
	var request msiCleanupRequest
	if err != nil || !exists || json.Unmarshal(data, &request) != nil ||
		request.Stamp != stamp || request.ParentPID != parent.pid || request.ParentCreated != parent.created || (request.Generation != "manual" && !msi.ValidGeneration(request.Generation)) ||
		time.Since(request.AuthorizedAt) < 0 || time.Since(request.AuthorizedAt) > time.Hour {
		return cleanupResult("cleanup_authorization_failed", true, false)
	}
	if err := os.Remove(requestPath); err != nil {
		return cleanupResult("cleanup_authorization_failed", true, false)
	}
	layout, err := productlayout.RemovedMSIData(directory)
	if err != nil {
		return cleanupResult("cleanup_scope_changed", true, false)
	}
	return applyCleanup(ctx, layout, "")
}
