package request

import (
	"testing"

	"sidravia/internal/installation/layout"
	"sidravia/internal/release"
)

func TestMSISelectionRequiresUserInstallation(t *testing.T) {
	for _, tc := range []struct {
		name, method, owner string
		allowed             bool
	}{
		{"user", "application", "user", true},
		{"machine", "unavailable", "system", false},
		{"machine-with-application-updates", "application", "system", false},
		{"unknown-owner", "application", "", false},
		{"machine-with-system-updates", "system", "system", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := layout.Installation{DataMode: layout.ModeInstalled, Package: "msi", Profile: "gui", UpdateMethod: tc.method, CommandOwner: tc.owner}
			for _, check := range []bool{false, true} {
				for _, kind := range []string{"", release.MSIInstaller} {
					got, managed, failure := ResolvePackage(facts, kind, check)
					if tc.allowed {
						if failure != nil || managed || got != release.MSIInstaller {
							t.Fatalf("check=%t kind=%q: got %q, managed=%t, failure=%v", check, kind, got, managed, failure)
						}
					} else if failure == nil || failure.Code != "apply_unavailable" || got != "" || managed {
						t.Fatalf("check=%t kind=%q: got %q, managed=%t, failure=%v", check, kind, got, managed, failure)
					}
				}
			}
		})
	}
}

func TestExternalUpdateOwnership(t *testing.T) {
	for _, tc := range []struct {
		pkg, method, blocked string
	}{
		{"rpm", "system", "system_package_managed"},
		{"deb", "system", "system_package_managed"},
		{"portable", "manual", "portable_download_only"},
		{"flatpak", "unavailable", "apply_unavailable"},
	} {
		for _, profile := range []string{"gui", "core"} {
			if tc.pkg == "flatpak" && profile == "core" {
				continue
			}
			t.Run(tc.pkg+"/"+profile, func(t *testing.T) {
				facts := layout.Installation{DataMode: layout.ModeInstalled, Package: tc.pkg, Profile: profile, UpdateMethod: tc.method}
				if tc.pkg == "portable" {
					facts.DataMode = layout.ModePortable
				}
				managed := tc.method == "system"
				got, system, failure := ResolvePackage(facts, "", true)
				if tc.pkg == "flatpak" {
					if got != "" || system || failure == nil || failure.Code != tc.blocked {
						t.Fatalf("sandbox check: %q %t %v", got, system, failure)
					}
				} else if got != profile+"-"+tc.pkg || system != managed || failure != nil {
					t.Fatalf("version hint: %q %t %v", got, system, failure)
				}
				for _, kind := range []string{"", "gui-portable", release.MSIInstaller} {
					got, system, failure := ResolvePackage(facts, kind, false)
					if got != "" || system != managed || failure == nil || failure.Code != tc.blocked {
						t.Fatalf("deployment with %q: %q %t %v", kind, got, system, failure)
					}
				}
				if got, _, failure := ResolvePackage(facts, release.MSIInstaller, true); got != "" || failure == nil {
					t.Fatal("check accepted an MSI override")
				}
			})
		}
	}
}
