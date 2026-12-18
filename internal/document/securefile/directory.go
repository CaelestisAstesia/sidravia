package securefile

import (
	"os"
	"path/filepath"
)

// EnsurePlainDirectory creates missing components individually and refuses
// links before descending. Callers retain their existing file and ACL checks.
func EnsurePlainDirectory(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return os.ErrInvalid
	}
	parent := filepath.Dir(path)
	if parent != path {
		if err := EnsurePlainDirectory(parent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && parent != path {
		if err = os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return os.ErrInvalid
	}
	return checkPlainComponent(path)
}
