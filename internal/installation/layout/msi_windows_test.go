package layout

import (
	"os"
	"testing"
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
