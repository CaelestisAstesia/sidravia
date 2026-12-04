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
	return filepath.Join(filepath.Dir(target.RuntimeInfoPath), "update-session-start.json")
}
