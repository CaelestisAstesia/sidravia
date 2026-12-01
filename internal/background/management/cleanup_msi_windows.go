//go:build windows

package management

import (
	"context"
	"encoding/json"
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

func msiCleanupContext(productCode, stamp string) (string, string, msiCleanupParent, error) {
	if !cleanupAccountAvailable() || stamp == "" || len(stamp) > 128 || strings.ContainsAny(stamp, "\x00\r\n\"") {
		return "", "", msiCleanupParent{}, errCleanupScopeChanged
	}
	product, err := windows.GUIDFromString(productCode)
	if err != nil || product == (windows.GUID{}) || product.String() != productCode {
		return "", "", msiCleanupParent{}, errCleanupScopeChanged
	}
	parent, err := winproc.ParentPID(uint32(os.Getpid()))
	if err != nil || parent == 0 {
		return "", "", msiCleanupParent{}, errCleanupScopeChanged
	}
	image, err := winproc.ExecutablePath(parent)
	system, systemErr := windows.GetSystemDirectory()
	if err != nil || systemErr != nil || !strings.EqualFold(image, filepath.Join(system, "msiexec.exe")) {
		return "", "", msiCleanupParent{}, errCleanupScopeChanged
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", "", msiCleanupParent{}, err
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parent)
	if err != nil {
		return "", "", msiCleanupParent{}, err
	}
	defer windows.CloseHandle(handle)
	created, err := winproc.CreationTime(handle)
	if err != nil {
		return "", "", msiCleanupParent{}, err
	}
	return filepath.Join(local, "Programs", "Sidravia"), filepath.Join(local, "Sidravia-uninstall"),
		msiCleanupParent{pid: parent, created: created}, nil
}

func AuthorizeMSICleanup(ctx context.Context, productCode, stamp string) CleanupResult {
	directory, receiptRoot, parent, err := msiCleanupContext(productCode, stamp)
	if err != nil {
		return cleanupResult("cleanup_identity_failed", false, false)
	}
	products, err := msi.Inventory(directory)
	product, found := products[productCode]
	if err != nil || !found || len(products) != 1 {
		return cleanupResult("cleanup_scope_changed", false, false)
	}
	generation, err := msi.Generation(product)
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
	directory, receiptRoot, parent, err := msiCleanupContext(productCode, stamp)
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
