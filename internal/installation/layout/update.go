package layout

import (
	"os"
	"path/filepath"
)

// UpdateCacheRoot returns the existing update cache location, separate from daemon
// data directories and from the install tree being replaced.
func UpdateCacheRoot() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Sidravia", "updates"), nil
}

// SessionRecoveryPath locates the installed updater's one-use daemon start grant
// next to the runtime registration for the same namespace.
func (target Layout) SessionRecoveryPath() string {
	root := filepath.Dir(target.RuntimeInfoPath)
	return filepath.Join(root, "session-recovery.json")
}
func (target Layout) PreviousSessionRecoveryPath() string {
	return filepath.Join(filepath.Dir(target.RuntimeInfoPath), "update-session-start.json")
}

// MaintenanceRecord chooses the only existing generation. Callers performing
// mutations must hold the resource's existing cross-version lock.
func MaintenanceRecord(current, previous string) (string, error) {
	exists := func(path string) (bool, error) {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() {
			return false, os.ErrInvalid
		}
		return true, nil
	}
	a, err := exists(current)
	if err != nil {
		return "", err
	}
	b, err := exists(previous)
	if err != nil {
		return "", err
	}
	if a && b {
		return "", os.ErrExist
	}
	if b {
		return previous, nil
	}
	return current, nil
}
