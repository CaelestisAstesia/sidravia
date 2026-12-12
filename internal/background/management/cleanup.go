package management

import (
	"errors"
	"os"

	"sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
)

type CleanupResult struct {
	Version      int      `json:"version"`
	OK           bool     `json:"ok"`
	Code         string   `json:"code"`
	Supported    bool     `json:"supported"`
	Categories   []string `json:"categories,omitempty"`
	Retained     []string `json:"retained,omitempty"`
	Confirmation string   `json:"confirmation,omitempty"`
}

func cleanupResult(code string, supported, ok bool) CleanupResult {
	return CleanupResult{Version: 1, OK: ok, Code: code, Supported: supported}
}

func installedCleanupLayout() (productlayout.Layout, CleanupResult) {
	ns, err := productlayout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil || !ns.IsProduction() {
		return productlayout.Layout{}, cleanupResult("unsupported", false, true)
	}
	layout, install, err := productlayout.ResolveInstallation()
	if err != nil {
		return layout, cleanupResult(productlayout.ErrorCode(err), false, false)
	}
	if supportsInstalledCleanup(install) {
		return layout, cleanupResult("ok", true, true)
	}
	return layout, cleanupResult("unsupported", false, true)
}

func supportsInstalledCleanup(install productlayout.Installation) bool {
	return install.IsPerUserMSI() || install.Package == "rpm" || install.Package == "deb"
}

var errCleanupScopeChanged = errors.New("the cleanup data scope changed")
