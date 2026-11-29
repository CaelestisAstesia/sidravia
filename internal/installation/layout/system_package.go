package layout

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
