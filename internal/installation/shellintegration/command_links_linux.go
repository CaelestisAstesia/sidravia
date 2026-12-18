//go:build linux

package shellintegration

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	productlayout "sidravia/internal/installation/layout"
)

var coreLinuxCommands = []string{"sidraviactl", "sidraviad", "sidraviamanager"}

// LinuxCommandLinks inspects or changes only links targeting this installation.
func LinuxCommandLinks(layout productlayout.Layout, operation Operation) (enabled, supported, changed bool, notice string, err error) {
	if productlayout.SystemManaged(layout) {
		if operation != Status {
			return true, false, false, "path_system_package", &Failure{Code: "unsupported", Cause: errRPMDesktopUnavailable}
		}
		return true, false, false, "path_system_package", nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return false, false, changed, "path_read_failed", errors.Join(errRPMDesktopUnavailable, err)
	}
	bin := filepath.Join(home, ".local", "bin")
	programs := append(slices.Clone(coreLinuxCommands), "sidravia_gui", "sidraviaupdater")
	active := coreLinuxCommands
	if executableFile(filepath.Join(layout.ExecutableDirectory, "sidravia_gui")) {
		active = slices.Clone(active)
		if _, err := os.Lstat(filepath.Join(layout.ExecutableDirectory, "sidraviactl")); errors.Is(err, os.ErrNotExist) {
			active = slices.DeleteFunc(active, func(name string) bool { return name == "sidraviactl" })
		}
		active = append(active, "sidravia_gui")
	}
	linkState := func(name string) (owned, conflict bool, err error) {
		link := filepath.Join(bin, name)
		value, err := os.Readlink(link)
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		if errors.Is(err, os.ErrInvalid) {
			return false, true, nil
		}
		if err != nil {
			info, statErr := os.Lstat(link)
			if statErr == nil && info.Mode()&os.ModeSymlink == 0 {
				return false, true, nil
			}
			return false, false, err
		}
		owned = value == filepath.Join(layout.ExecutableDirectory, name)
		return owned, !owned, nil
	}
	if operation != Status {
		err := func() (resultErr error) {
			if err := ensurePlainDirectory(bin); err != nil {
				return err
			}
			unlock, err := lockAutostartDirectory(bin)
			if err != nil {
				return err
			}
			defer unlock()
			if operation == DisablePath {
				for _, name := range programs {
					owned, _, err := linkState(name)
					if err != nil {
						resultErr = errors.Join(resultErr, err)
					} else if owned {
						removeErr := os.Remove(filepath.Join(bin, name))
						changed = changed || removeErr == nil
						resultErr = errors.Join(resultErr, removeErr)
					}
				}
				return resultErr
			}
			if operation != EnablePath {
				return &Failure{Code: "unsupported", Cause: errRPMDesktopUnavailable}
			}
			var missing []string
			for _, name := range active {
				owned, conflict, err := linkState(name)
				if err != nil || conflict || !executableFile(filepath.Join(layout.ExecutableDirectory, name)) {
					return &Failure{Code: "path_link_conflict", Cause: errors.Join(errRPMDesktopConflict, err)}
				}
				if !owned {
					missing = append(missing, name)
				}
			}
			var created []string
			for _, name := range missing {
				err := os.Symlink(filepath.Join(layout.ExecutableDirectory, name), filepath.Join(bin, name))
				if err != nil {
					for _, prior := range slices.Backward(created) {
						owned, _, inspectErr := linkState(prior)
						if inspectErr != nil {
							err = errors.Join(err, inspectErr)
						} else if owned {
							err = errors.Join(err, os.Remove(filepath.Join(bin, prior)))
						}
					}
					return err
				}
				created = append(created, name)
			}
			changed = len(created) > 0
			return nil
		}()
		if err != nil {
			return false, true, changed, "path_write_failed", err
		}
	}
	if err := plainDirectory(bin); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, false, changed, "path_read_failed", err
	}
	ownedCount, conflict := 0, false
	for _, name := range active {
		owned, foreign, err := linkState(name)
		if err != nil {
			return false, false, changed, "path_read_failed", err
		}
		if owned {
			ownedCount++
		}
		conflict = conflict || foreign
	}
	if conflict {
		return ownedCount > 0, true, changed, "path_link_conflict", nil
	}
	if ownedCount > 0 && ownedCount != len(active) {
		return true, true, changed, "path_links_incomplete", nil
	}
	enabled = ownedCount == len(active)
	shadowed := false
	for _, entry := range strings.Split(os.Getenv("PATH"), ":") {
		if entry == "" {
			entry = "."
		}
		directory, err := filepath.Abs(entry)
		if err != nil {
			return enabled, true, changed, "path_read_failed", err
		}
		if directory == bin {
			if shadowed {
				return enabled, true, changed, "path_shadowed", nil
			}
			return enabled, true, changed, "path_links", nil
		}
		for _, name := range active {
			shadowed = shadowed || executableFile(filepath.Join(directory, name))
		}
	}
	return enabled, true, changed, "path_missing", nil
}
