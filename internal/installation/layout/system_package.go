package layout

import "path/filepath"

const RPMExecutableDirectory = "/usr/lib64/sidravia"
const DEBExecutableDirectory = "/usr/lib/sidravia"

// SystemPackage rechecks installed package ownership evidence. Callers holding
// journalled Layout paths continue to use those original paths for recovery.
func SystemPackage(layout Layout) (manager string, core bool) {
	if layout.Mode != ModeInstalled {
		return "", false
	}
	manager, core, err := systemPackage(layout.ExecutableDirectory)
	if err != nil {
		return "", false
	}
	return manager, core
}

func SystemManaged(layout Layout) bool {
	manager, _ := SystemPackage(layout)
	return manager != ""
}

// PackageDirectory only returns fixed system installation roots.
func PackageDirectory(manager string) string {
	switch manager {
	case "rpm":
		return RPMExecutableDirectory
	case "deb":
		return DEBExecutableDirectory
	}
	return ""
}

// CheckPackageMarker checks the package identity required by the start gate.
// Missing markers are reported separately for compatibility with the RPM gate.
func CheckPackageMarker(directory, manager string) (bool, error) {
	if PackageDirectory(manager) == "" {
		return false, &installationError{"layout_invalid", nil}
	}
	value, found, err := readMetadata(filepath.Join(directory, "sidravia."+manager), descriptionLimit)
	if err != nil {
		return found, err
	}
	if found && value != "sidravia-"+manager+"-v1\n" {
		return true, &installationError{"layout_invalid", nil}
	}
	return found, nil
}
