package cli

import (
	"golang.org/x/sys/windows"
	"path/filepath"
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/layout"
)

// Never substitute a desktop user's private files for protected service data.
func serviceLocations(l layout.Layout) layout.Layout {
	l.ConfigurationsPath, l.RuntimeInfoPath = "", ""
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return l
	}
	root := filepath.Join(system, "ServiceProfiles", "Sidravia", "AppData", "Local", "Sidravia")

	sid, err := winservice.EligibleOperatorSID()
	if err != nil {
		return l
	}
	if registered, err := winservice.CheckOperatorRegistration(sid); err == nil && registered {
		l.ConfigurationsPath = layout.OperatorCatalog(root, sid)
	}
	return l
}
