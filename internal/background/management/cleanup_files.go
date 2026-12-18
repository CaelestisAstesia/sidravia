//go:build linux || windows

package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/update/usercache"
)

type cleanupSnapshot struct {
	settingsFingerprint string
	catalogs            []string
	preferences         []string
	runtimeFiles        []string
	logs                []string
	updates             usercache.Installed
}

const legacyCleanupCatalog = "configurations.json"

var cleanupLogName = regexp.MustCompile(`^(?:(?:daemon|sidraviad)(?:-[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6})?|cli|ctl|manager|updater)\.log(?:\.[0-9]+)?$|^msi-uninstall\.json$`)

func inspectCleanup(layout productlayout.Layout) (cleanupSnapshot, error) {
	configRoot := filepath.Dir(layout.ConfigurationsPath)
	logRoot := filepath.Dir(layout.DaemonLogPath)
	var result cleanupSnapshot
	stamp := sha256.New()
	for _, name := range []string{productlayout.AlphaBackupName, productlayout.PreviousConfigurationsFileName, productlayout.ConfigurationsFileName, productlayout.PreviousPreferencesFileName, productlayout.PreferencesFileName} {
		path := filepath.Join(configRoot, name)
		info, err := cleanupFileInfo(path)
		if err != nil {
			return result, err
		}
		fmt.Fprintln(stamp, path)
		if info == nil {
			continue
		}
		fmt.Fprintln(stamp, info.Size(), info.ModTime().UnixNano())
		if name == productlayout.PreviousPreferencesFileName || name == productlayout.PreferencesFileName {
			result.preferences = append(result.preferences, path)
		} else {
			result.catalogs = append(result.catalogs, path)
		}
	}
	runtimePaths := []string{layout.RuntimeInfoPath}
	if runtime.GOOS == "windows" && layout.Mode == productlayout.ModeInstalled {
		runtimePaths = append(runtimePaths, layout.SessionRecoveryPath(), layout.PreviousSessionRecoveryPath())
	}
	for _, path := range runtimePaths {
		if info, err := cleanupFileInfo(path); err != nil {
			return result, err
		} else if info != nil {
			result.runtimeFiles = append(result.runtimeFiles, path)
		}
	}
	if exists, err := cleanupDirectory(logRoot); err != nil {
		return result, err
	} else if exists {
		root, err := os.OpenRoot(logRoot)
		if err != nil {
			return result, err
		}
		defer root.Close()
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			return result, err
		}
		for _, entry := range entries {
			if !cleanupLogName.MatchString(entry.Name()) {
				continue
			}
			info, err := root.Lstat(entry.Name())
			if err != nil || !info.Mode().IsRegular() || !checkCleanupOwner(filepath.Join(logRoot, entry.Name()), info) {
				return result, errors.Join(err, errCleanupScopeChanged)
			}
			result.logs = append(result.logs, filepath.Join(logRoot, entry.Name()))
		}
	}
	cacheRoot := filepath.Dir(layout.RuntimeInfoPath)
	if exists, err := cleanupDirectory(filepath.Join(cacheRoot, "updates")); err != nil {
		return result, err
	} else if exists {
		for _, child := range []string{"candidates", "github"} {
			if _, err := cleanupDirectory(filepath.Join(cacheRoot, "updates", child)); err != nil {
				return result, err
			}
		}
		result.updates, err = usercache.InspectInstalled(cacheRoot, layout.ExecutableDirectory)
		if err != nil {
			return result, err
		}
	}
	result.settingsFingerprint = hex.EncodeToString(stamp.Sum(nil))
	return result, nil
}

func cleanupDirectory(path string) (bool, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false, errCleanupScopeChanged
	}
	parent := filepath.Dir(path)
	if parent != path {
		exists, err := cleanupDirectory(parent)
		if err != nil || !exists {
			return false, err
		}
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !cleanupPlainPath(path) {
		return false, errors.Join(err, errCleanupScopeChanged)
	}
	return true, nil
}

func cleanupFileInfo(path string) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	exists, err := cleanupDirectory(dir)
	if err != nil || !exists {
		return nil, err
	}
	parent, err := os.Lstat(dir)
	if err != nil || !checkCleanupOwner(dir, parent) {
		return nil, errors.Join(err, errCleanupScopeChanged)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || !checkCleanupOwner(path, info) {
		return nil, errors.Join(err, errCleanupScopeChanged)
	}
	return info, nil
}

func (snapshot cleanupSnapshot) confirmation(hasRuntime bool) string {
	stamp := sha256.New()
	fmt.Fprintln(stamp, snapshot.settingsFingerprint, hasRuntime)
	for _, category := range snapshot.categories() {
		if category != "runtime" {
			fmt.Fprintln(stamp, category)
		}
	}
	return hex.EncodeToString(stamp.Sum(nil))
}

func (snapshot cleanupSnapshot) matchesConfirmation(confirmation string) bool {
	hasRuntime := len(snapshot.runtimeFiles) > 0
	// A daemon may remove its runtime record before apply acquires the lease.
	return confirmation == snapshot.confirmation(hasRuntime) ||
		!hasRuntime && confirmation == snapshot.confirmation(true)
}

func (snapshot cleanupSnapshot) allows(current cleanupSnapshot) bool {
	if snapshot.settingsFingerprint != current.settingsFingerprint {
		return false
	}
	allowed := snapshot.categories()
	for _, category := range current.categories() {
		if !slices.Contains(allowed, category) {
			return false
		}
	}
	return true
}

func (snapshot cleanupSnapshot) categories() []string {
	var categories []string
	if len(snapshot.catalogs) != 0 {
		categories = append(categories, "configurations_and_credentials")
	}
	if len(snapshot.preferences) != 0 {
		categories = append(categories, "gui_settings")
	}
	if len(snapshot.runtimeFiles) != 0 {
		categories = append(categories, "runtime")
	}
	if len(snapshot.logs) != 0 {
		categories = append(categories, "logs")
	}
	if snapshot.updates.Present() {
		categories = append(categories, "update_cache")
	}
	return categories
}

func (snapshot cleanupSnapshot) remove(ctx context.Context) error {
	for _, path := range slices.Concat(snapshot.catalogs, snapshot.preferences, snapshot.runtimeFiles, snapshot.logs) {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := filepath.Dir(path)
		expected, err := cleanupFileInfo(path)
		if err != nil {
			return err
		}
		if expected == nil {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		observed, err := root.Lstat(name)
		if err == nil && os.SameFile(expected, observed) {
			err = root.Remove(name)
		} else if err == nil {
			err = errCleanupScopeChanged
		}
		if err := errors.Join(err, root.Close()); err != nil {
			return err
		}
	}
	return snapshot.updates.Remove(ctx)
}
