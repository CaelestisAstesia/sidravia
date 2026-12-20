package layout

import (
	"os"
	"testing"

	"sidravia/internal/installation/msi"
)

// Run on an isolated Windows host after installing the corresponding package.
func TestInstalledMSIScope(t *testing.T) {
	for _, tc := range []struct {
		env, method, owner string
	}{
		{"SIDRAVIA_TEST_USER_MSI_DIR", "application", "user"},
		{"SIDRAVIA_TEST_MACHINE_MSI_DIR", "unavailable", "system"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			dir := os.Getenv(tc.env)
			if dir == "" {
				t.Skip("no installation supplied")
			}
			scope, other := msi.PerUser, msi.PerMachine
			if tc.owner == "system" {
				scope, other = other, scope
			}
			installed, err := scope.Inventory(dir)
			if err != nil || len(installed) == 0 {
				t.Fatalf("missing expected MSI owner: %v", err)
			}
			for code := range installed {
				if _, found, err := other.Registration(code, dir); err == nil || found {
					t.Fatal("opposite scope did not reject the existing product")
				}
			}
			facts, err := Inspect(dir)
			if err != nil {
				t.Fatal(err)
			}
			if facts.DataMode != ModeInstalled || facts.Package != "msi" || facts.UpdateMethod != tc.method || facts.CommandOwner != tc.owner || facts.IsPerUserMSI() != (tc.owner == "user") {
				t.Fatalf("unexpected MSI facts: %+v", facts)
			}
		})
	}
}
