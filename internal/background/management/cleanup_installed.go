//go:build linux || windows

package management

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/instancelock"
	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/startgate"
)

// Cleanup previews installed data, or applies an explicitly confirmed preview
// without borrowing a daemon's live catalog.
func Cleanup(ctx context.Context, identity daemonctl.Identity, confirmation string, apply bool) CleanupResult {
	layout, result := installedCleanupLayout()
	if !result.Supported || !result.OK {
		if apply {
			result.OK = false
		}
		return result
	}
	if !cleanupAccountAvailable() {
		return cleanupResult("cleanup_identity_failed", false, false)
	}
	layout, managed, err := cleanupDataLayout(layout)
	if err != nil {
		return cleanupResult("cleanup_scope_changed", true, false)
	}
	snapshot, err := inspectCleanup(layout)
	if err != nil {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	if !apply {
		result.Confirmation = snapshot.confirmation
		result.Categories = snapshot.categories()
		result.Retained = cleanupRetained(layout)
		return result
	}
	if confirmation == "" || confirmation != snapshot.confirmation {
		return cleanupResult("cleanup_preview_expired", true, false)
	}

	release, err := acquireCleanupLease()
	if errors.Is(err, instancelock.ErrBusy) {
		if !stopCleanupBackend(ctx, identity, managed) {
			return cleanupResult("cleanup_busy", true, false)
		}
		release, err = waitForCleanupLease(ctx)
	}
	if err != nil {
		return cleanupLeaseFailure(err)
	}
	defer release()
	gate, err := startgate.AcquireStart()
	if err != nil {
		return cleanupResult("cleanup_busy", true, false)
	}
	defer gate()
	validated, _, err := cleanupDataLayout(layout)
	if err != nil {
		return cleanupResult("cleanup_scope_changed", true, false)
	}
	return applyCleanup(ctx, validated, confirmation)
}

func stopCleanupBackend(ctx context.Context, identity daemonctl.Identity, managed bool) bool {
	if managed {
		_, err := RunService(ctx, identity, servicecommand.Request{Action: "stop"})
		return err == nil
	}
	probe, err := daemonctl.Probe(identity)
	return err == nil && probe.State == daemonctl.ProbeReachable &&
		daemonctl.StopGeneration(ctx, identity, probe.Info) == nil
}

func waitForCleanupLease(ctx context.Context) (func() error, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		release, err := acquireCleanupLease()
		if !errors.Is(err, instancelock.ErrBusy) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, instancelock.ErrBusy
		case <-ticker.C:
		}
	}
}

func cleanupLeaseFailure(err error) CleanupResult {
	if errors.Is(err, instancelock.ErrBusy) {
		return cleanupResult("cleanup_busy", true, false)
	}
	return cleanupResult("cleanup_scope_unavailable", true, false)
}

func applyCleanup(ctx context.Context, layout productlayout.Layout, confirmation string) CleanupResult {
	if !cleanupBackendStopped(layout) {
		return cleanupResult("cleanup_busy", true, false)
	}
	snapshot, err := inspectCleanup(layout)
	if err != nil {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	if confirmation != "" && snapshot.confirmation != confirmation {
		return cleanupResult("cleanup_preview_expired", true, false)
	}
	if len(snapshot.categories()) == 0 {
		result := cleanupResult("cleanup_no_data", true, true)
		result.Retained = cleanupRetained(layout)
		return result
	}
	configRoot := filepath.Dir(layout.ConfigurationsPath)
	if err := os.MkdirAll(configRoot, 0700); err != nil {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	if exists, err := cleanupDirectory(configRoot); err != nil || !exists {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	owner, err := os.Lstat(configRoot)
	if err != nil || !checkCleanupOwner(configRoot, owner) {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	preferenceLock, err := lockCleanupPreferences(filepath.Join(configRoot, "gui-settings.json.lock"))
	if err != nil {
		return cleanupResult("cleanup_busy", true, false)
	}
	defer preferenceLock.Close()
	confirmed, err := inspectCleanup(layout)
	if err != nil || confirmed.confirmation != snapshot.confirmation {
		return cleanupResult("cleanup_preview_expired", true, false)
	}
	snapshot = confirmed
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return cleanupResult("cleanup_scope_unavailable", true, false)
	}
	var catalogs []*configstore.Catalog
	for _, file := range snapshot.catalogs {
		catalog, err := configstore.OpenCatalogWithCredentials(ctx, store, file, credentialstore.New(layout))
		if err != nil {
			return cleanupResult("cleanup_catalog_unavailable", true, false)
		}
		catalogs = append(catalogs, catalog)
	}
	for _, catalog := range catalogs {
		if err := catalog.ClearConfigurations(ctx); err != nil {
			if errors.Is(err, configstore.ErrCredentialCleanupPending) {
				return cleanupResult("cleanup_credentials_pending", true, false)
			}
			return cleanupResult("cleanup_catalog_unavailable", true, false)
		}
	}
	if err := advanceCleanupGeneration(preferenceLock); err != nil {
		return cleanupResult("cleanup_files_pending", true, false)
	}
	if err := snapshot.remove(ctx); err != nil {
		return cleanupResult("cleanup_files_pending", true, false)
	}
	result := cleanupResult("cleanup_completed", true, true)
	result.Retained = cleanupRetained(layout)
	return result
}

func advanceCleanupGeneration(lock *os.File) error {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	if _, err := lock.WriteAt([]byte(hex.EncodeToString(token[:])), 0); err != nil {
		return err
	}
	if err := lock.Truncate(32); err != nil {
		return err
	}
	return lock.Sync()
}
