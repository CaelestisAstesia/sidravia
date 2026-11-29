package layout

import (
	"encoding/xml"
	"path/filepath"

	"sidravia/internal/release"
)

func hasQtEvidence(directory string) (bool, error) {
	inventory, err := present(filepath.Join(directory, "components.xml"))
	if err != nil {
		return false, err
	}
	maintenance, err := present(filepath.Join(directory, "sidravia-maintenance.exe"))
	return inventory || maintenance, err
}

// qtProfile uses IFW's inventory as the installed component record.
func qtProfile(directory string) (string, error) {
	maintenance, err := statRunner(filepath.Join(directory, "sidravia-maintenance.exe"))
	if err != nil {
		return "", err
	}
	data, hasInventory, err := readMetadata(filepath.Join(directory, "components.xml"), release.ReleaseManifestLimit)
	if err != nil {
		return "", err
	}
	if !maintenance || !hasInventory {
		return "", &installationError{"layout_conflict", nil}
	}
	var inventory struct {
		XMLName    xml.Name `xml:"Packages"`
		Name       string   `xml:"ApplicationName"`
		Components []string `xml:"Package>Name"`
	}
	if xml.Unmarshal([]byte(data), &inventory) != nil || inventory.Name != "Sidravia" {
		return "", &installationError{"layout_conflict", nil}
	}
	var core, gui bool
	for _, id := range inventory.Components {
		switch id {
		case release.QtCoreComponent:
			if core {
				return "", &installationError{"layout_conflict", nil}
			}
			core = true
		case release.QtGUIComponent:
			if gui {
				return "", &installationError{"layout_conflict", nil}
			}
			gui = true
		default:
			return "", &installationError{"layout_conflict", nil}
		}
	}
	if !core {
		return "", &installationError{"layout_conflict", nil}
	}
	if gui {
		return "gui", nil
	}
	return "core", nil
}
