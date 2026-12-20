//go:build windows

package layout

import "sidravia/internal/installation/msi"

func (i Installation) UsesMachineService() (bool, error) {
	if i.DataMode != ModeInstalled || i.Package != "msi" || i.CommandOwner != "system" {
		return false, nil
	}
	return msi.MachineServiceInstalled()
}

func msiInstallation(directory string) (Installation, error) {
	// Inventory rejects conflicting updater ownership in the other scope.
	// Never try another scope after a failure to validate the first.
	for _, scope := range []msi.Scope{msi.PerUser, msi.PerMachine} {
		profile, err := msiProfile(directory, scope)
		if err != nil {
			return Installation{}, err
		}
		if profile == "" {
			continue
		}
		if scope == msi.PerUser {
			return Installation{ModeInstalled, "msi", profile, "application", "user"}, nil
		}
		// No system-scope update package is currently published.
		return Installation{ModeInstalled, "msi", profile, "unavailable", "system"}, nil
	}
	return Installation{}, nil
}

func msiProfile(directory string, scope msi.Scope) (string, error) {
	installed, err := scope.Inventory(directory)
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
		desktop, err := scope.HasDesktop(product)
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
