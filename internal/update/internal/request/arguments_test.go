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
					got, managed, failure := resolvePackage(facts, kind, check)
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
