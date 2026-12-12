package management

import (
	"testing"

	productlayout "sidravia/internal/installation/layout"
)

func TestInstalledCleanupScope(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, method, owner string
		allowed                  bool
	}{
		{"user MSI", "msi", "application", "user", true},
		{"machine MSI", "msi", "unavailable", "system", false},
		{"unknown MSI", "msi", "", "", false},
		{"rpm", "rpm", "system", "system", true},
		{"deb", "deb", "system", "system", true},
		{"flatpak", "flatpak", "unavailable", "unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			install := productlayout.Installation{DataMode: productlayout.ModeInstalled, Package: tc.pkg, UpdateMethod: tc.method, CommandOwner: tc.owner}
			if got := supportsInstalledCleanup(install); got != tc.allowed {
				t.Fatalf("cleanup supported = %t, want %t", got, tc.allowed)
			}
		})
	}
}
