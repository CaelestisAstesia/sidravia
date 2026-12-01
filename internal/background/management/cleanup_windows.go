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

	"sidravia/internal/background/instancelock"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/msi"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/process/winproc"
)

func cleanupDataLayout(layout productlayout.Layout) (productlayout.Layout, bool, error) {
	return layout, false, nil
}

func acquireCleanupLease() (func() error, error) {
	release, err := instancelock.Acquire()
	if err != nil {
		return nil, err
	}
	legacy, err := instancelock.AcquireLegacy()
	if err != nil {
		return nil, errors.Join(err, release())
	}
	return func() error { return errors.Join(legacy(), release()) }, nil
}

func cleanupPlainPath(path string) bool { return winproc.CheckPlainPath(path) == nil }

func checkCleanupOwner(path string, info os.FileInfo) bool {
	if !cleanupPlainPath(path) {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return false
	}
	if info.IsDir() {
		return true
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	return winproc.CheckSingleLink(file) == nil
}

func cleanupAccountAvailable() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) &&
		!user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) && !user.User.Sid.IsWellKnown(windows.WinNetworkServiceSid)
}

func cleanupBackendStopped(layout productlayout.Layout) bool {
	info, err := cleanupFileInfo(layout.RuntimeInfoPath)
	if err != nil {
		return false
	}
	if info == nil {
		return true
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return false
	}
	data, exists, err := store.Read(context.Background(), layout.RuntimeInfoPath, 16<<10)
	if err != nil || !exists {
		return err == nil
	}
	runtime, err := contract.DecodeRuntimeInfo(data)
	if err != nil {
		return false
	}
	image, err := winproc.ExecutablePath(uint32(runtime.PID))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return true
	}
	return err == nil && !strings.EqualFold(filepath.Base(image), "sidraviad.exe")
}

func cleanupRetained(layout productlayout.Layout) []string {
	cache := filepath.Dir(layout.RuntimeInfoPath)
	var retained []string
	if _, err := os.Lstat(filepath.Join(cache, "announcement-webview")); !errors.Is(err, os.ErrNotExist) {
		retained = append(retained, "shared_announcement_cache")
	}
	entries, err := os.ReadDir(filepath.Join(cache, "updates"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return append(retained, "msi_recovery_records")
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "msi-") {
			return append(retained, "msi_recovery_records")
		}
	}
	return retained
}

type msiCleanupRequest struct {
	Stamp        string
	Generation   string
	AuthorizedAt time.Time
}

func msiCleanupContext(productCode, stamp string) (string, string, error) {
	if !cleanupAccountAvailable() || stamp == "" || len(stamp) > 128 || strings.ContainsAny(stamp, "\x00\r\n\"") {
		return "", "", errCleanupScopeChanged
	}
	product, err := windows.GUIDFromString(productCode)
	if err != nil || product == (windows.GUID{}) || product.String() != productCode {
		return "", "", errCleanupScopeChanged
	}
	parent, err := winproc.ParentPID(uint32(os.Getpid()))
	if err != nil || parent == 0 {
		return "", "", errCleanupScopeChanged
	}
	image, err := winproc.ExecutablePath(parent)
	system, systemErr := windows.GetSystemDirectory()
	if err != nil || systemErr != nil || !strings.EqualFold(image, filepath.Join(system, "msiexec.exe")) {
		return "", "", errCleanupScopeChanged
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(local, "Programs", "Sidravia"), filepath.Join(local, "Sidravia-uninstall"), nil
}

func AuthorizeMSICleanup(ctx context.Context, productCode, stamp string) CleanupResult {
	directory, receiptRoot, err := msiCleanupContext(productCode, stamp)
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
		data, err = json.Marshal(msiCleanupRequest{Stamp: stamp, Generation: generation, AuthorizedAt: time.Now().UTC()})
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
	directory, receiptRoot, err := msiCleanupContext(productCode, stamp)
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
		request.Stamp != stamp || (request.Generation != "manual" && !msi.ValidGeneration(request.Generation)) ||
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
