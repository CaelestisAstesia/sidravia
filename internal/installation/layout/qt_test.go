package layout

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQtProfileComesFromInstalledComponents(t *testing.T) {
	const core = "<Package><Name>org.sidravia.core</Name></Package>"
	const gui = "<Package><Name>org.sidravia.gui</Name></Package>"
	for _, scenario := range []struct {
		name, packages, kind string
		valid                bool
	}{
		{"core", core, "core", true},
		{"gui even with missing GUI executable", core + gui, "gui", true},
		{"missing mandatory Core", gui, "", false},
		{"duplicate components", core + core, "", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "sidravia-maintenance.exe"), nil, 0700); err != nil {
				t.Fatal(err)
			}
			inventory := "<Packages><ApplicationName>Sidravia</ApplicationName>" + scenario.packages + "</Packages>"
			if err := os.WriteFile(filepath.Join(directory, "components.xml"), []byte(inventory), 0600); err != nil {
				t.Fatal(err)
			}
			kind, err := qtProfile(directory)
			if kind != scenario.kind || scenario.valid && err != nil || !scenario.valid && (err == nil || ErrorCode(err) != "layout_conflict") {
				t.Fatalf("got kind=%q, err=%v for %v", kind, err, scenario.name)
			}
		})
	}
}

func TestMissingQtMaintenanceRequiresRepair(t *testing.T) {
	directory := t.TempDir()
	if kind, err := qtProfile(directory); kind != "" || (err == nil || ErrorCode(err) != "layout_conflict") {
		t.Fatalf("missing Qt registration resolved to %q, %v", kind, err)
	}

	if err := os.WriteFile(filepath.Join(directory, "components.xml"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	if kind, err := qtProfile(directory); kind != "" || (err == nil || ErrorCode(err) != "layout_conflict") {
		t.Fatalf("partially missing Qt registration resolved to %q, %v", kind, err)
	}
}
