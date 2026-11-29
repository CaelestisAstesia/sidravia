package request

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/release"

	productlayout "sidravia/internal/installation/layout"
)

// Package request follows the current layout, never a release fallback: a GUI
// installation must not silently lose its GUI by selecting a core-only asset.
func DefaultPackageKind(goos, arch string, layout productlayout.Layout) string {
	if goos == "windows" && release.DesktopArchitecture(arch) {
		if info, err := os.Stat(filepath.Join(layout.ExecutableDirectory, "Sidravia.exe")); err == nil && info.Mode().IsRegular() {
			return "gui-portable"
		}
	}
	if goos == "linux" && release.DesktopArchitecture(arch) && layout.Mode == productlayout.ModePortable {
		if info, err := os.Stat(filepath.Join(layout.ExecutableDirectory, "sidravia_gui")); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return "gui-portable"
		}
	}
	return "core-portable"
}

// windowsInstalledKind uses IFW's inventory as the installed component record.
func windowsInstalledKind(layout productlayout.Layout) (string, error) {
	if MSIInstallation(layout) {
		return release.MSIGUIInstaller, nil
	}
	root, err := os.OpenRoot(layout.ExecutableDirectory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	maintenance, err := root.Lstat("sidravia-maintenance.exe")
	if err != nil || !maintenance.Mode().IsRegular() {
		return "", release.ErrMetadata
	}
	info, err := root.Lstat("components.xml")
	if err != nil || !info.Mode().IsRegular() || info.Size() > release.ReleaseManifestLimit {
		return "", release.ErrMetadata
	}
	file, err := root.Open("components.xml")
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, release.ReleaseManifestLimit+1))
	if err != nil || len(data) > release.ReleaseManifestLimit {
		return "", release.ErrMetadata
	}
	var inventory struct {
		XMLName    xml.Name `xml:"Packages"`
		Name       string   `xml:"ApplicationName"`
		Components []string `xml:"Package>Name"`
	}
	if xml.Unmarshal(data, &inventory) != nil || inventory.Name != "Sidravia" {
		return "", release.ErrMetadata
	}
	var core, gui bool
	for _, id := range inventory.Components {
		switch id {
		case release.QtCoreComponent:
			if core {
				return "", release.ErrMetadata
			}
			core = true
		case release.QtGUIComponent:
			if gui {
				return "", release.ErrMetadata
			}
			gui = true
		default:
			return "", release.ErrMetadata
		}
	}
	if !core {
		return "", release.ErrMetadata
	}
	if gui {
		return release.QtGUIRepository, nil
	}
	return release.QtCoreRepository, nil
}

// MSIInstallation checks the prototype destination and MSI-owned marker.
func MSIInstallation(layout productlayout.Layout) bool {
	if layout.Mode != productlayout.ModeInstalled {
		return false
	}
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Sidravia-MSI-PoC")
	if !filepath.IsAbs(dir) || !strings.EqualFold(filepath.Clean(layout.ExecutableDirectory), dir) {
		return false
	}
	info, err := os.Lstat(filepath.Join(dir, "sidravia-msi-poc"))
	return err == nil && info.Mode().IsRegular() && info.Size() == 0
}
