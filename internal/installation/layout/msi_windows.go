//go:build windows

package layout

import "sidravia/internal/installation/msi"

func msiProfile(directory string) (string, error) {
	installed, err := msi.Inventory(directory)
	if err != nil {
		return "", &installationError{"msi_registration_conflict", err}
	}
	// A committed update may retain the predecessor until its cleanup is
	// retried. Both registrations must still describe the same installation.
	if len(installed) > 2 {
		return "", &installationError{"msi_registration_conflict", nil}
	}
	profile := ""
	for _, product := range installed {
		desktop, err := msi.HasDesktop(product)
		if err != nil {
			return "", &installationError{"msi_feature_conflict", err}
		}
		current := "core"
		if desktop {
			current = "gui"
		}
		if profile != "" && profile != current {
			return "", &installationError{"msi_feature_conflict", nil}
		}
		profile = current
	}
	return profile, nil
}
