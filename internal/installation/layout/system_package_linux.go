package layout

import (
	"os"
	"path/filepath"
	"syscall"
)

func systemPackage(directory string) (string, bool, error) {
	var owner string
	var isCore bool
	for _, manager := range []string{"rpm", "deb"} {
		base := "sidravia." + manager
		payload, found, err := readMetadata(filepath.Join(directory, base), descriptionLimit)
		if err != nil {
			return "", false, err
		}
		core, hasCore, err := readMetadata(filepath.Join(directory, base+"-core"), descriptionLimit)
		if err != nil {
			return "", false, err
		}
		lifecycle, hasLifecycle, err := readMetadata(filepath.Join(directory, base+"-lifecycle"), descriptionLimit)
		if err != nil {
			return "", false, err
		}
		if !found && !hasCore && !hasLifecycle && directory != PackageDirectory(manager) {
			continue
		}
		if !found || !hasLifecycle || directory != PackageDirectory(manager) || owner != "" ||
			payload != "sidravia-"+manager+"-v1\n" ||
			(hasLifecycle && lifecycle != "sidravia-"+manager+"-lifecycle-v1\n") ||
			(hasCore && core != "sidravia-"+manager+"-core-v1\n") {
			return "", false, &installationError{"layout_conflict", nil}
		}
		for _, name := range []string{".", base, base + "-lifecycle"} {
			if err := checkPackageOwner(directory, name); err != nil {
				return "", false, err
			}
		}
		if hasCore {
			if err := checkPackageOwner(directory, base+"-core"); err != nil {
				return "", false, err
			}
		}
		owner, isCore = manager, hasCore
	}
	return owner, isCore, nil
}

// System package files live in a root-owned directory writable only by the
// packaging account. The transaction scripts separately check the package DB.
func checkPackageOwner(directory, name string) error {
	info, err := os.Lstat(filepath.Join(directory, name))
	if err != nil {
		return &installationError{"layout_read_failed", err}
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Uid != 0 || info.Mode().Perm()&0022 != 0 ||
		(name == "." && !info.IsDir()) || (name != "." && !info.Mode().IsRegular()) {
		return &installationError{"layout_conflict", nil}
	}
	return nil
}
