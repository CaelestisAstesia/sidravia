package layout

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallationDescriptionEvidence(t *testing.T) {
	t.Setenv("SIDRAVIA_DEVELOPMENT", "")
	for _, scenario := range []struct {
		name, content string
		write, legacy bool
		code, pack    string
	}{
		{name: "missing", code: "layout_missing"},
		{name: "old only", legacy: true, code: "layout_legacy_portable"},
		{name: "mixed", content: PortableCoreDescription, write: true, legacy: true, code: "layout_conflict"},
		{name: "empty", write: true, code: "layout_invalid"},
		{name: "future", content: "sidravia-layout-v2 portable core\n", write: true, code: "layout_invalid"},
		{name: "truncated", content: strings.TrimSuffix(PortableCoreDescription, "\n"), write: true, code: "layout_invalid"},
		{name: "oversize", content: strings.Repeat("a", 257), write: true, code: "layout_invalid"},
		{name: "portable", content: PortableCoreDescription, write: true, pack: "portable"},
		{name: "gui missing", content: PortableGUIDescription, write: true, code: "layout_conflict"},
		{name: "installed without installer evidence", content: InstalledDescription, write: true, code: "layout_conflict"},
		{name: "explicit development", content: DevelopmentDescription, write: true, pack: "development"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			directory := t.TempDir()
			if scenario.write {
				writeEvidence(t, directory, DescriptionName, scenario.content, 0600)
			}
			if scenario.legacy {
				writeEvidence(t, directory, "sidravia.portable", "", 0600)
			}
			facts, err := Inspect(directory)
			if scenario.code != "" {
				if err == nil || ErrorCode(err) != scenario.code {
					t.Fatalf("want %s, got %+v, %v", scenario.code, facts, err)
				}
			} else if err != nil || facts.Package != scenario.pack {
				t.Fatalf("want %s, got %+v, %v", scenario.pack, facts, err)
			}
		})
	}
}

func TestPortableProfileDoesNotChangeWithRunner(t *testing.T) {
	directory := t.TempDir()
	runner := "sidravia_gui"
	if runtime.GOOS == "windows" {
		runner = "Sidravia.exe"
	}
	writeEvidence(t, directory, runner, "fixture", 0700)
	writeEvidence(t, directory, DescriptionName, PortableCoreDescription, 0600)
	if _, err := Inspect(directory); err == nil || ErrorCode(err) != "layout_conflict" {
		t.Fatalf("core with runner: %v", err)
	}
	writeEvidence(t, directory, DescriptionName, PortableGUIDescription, 0600)
	facts, err := Inspect(directory)
	if err != nil || facts.Profile != "gui" || facts.UpdateMethod != "manual" {
		t.Fatalf("gui portable: %+v, %v", facts, err)
	}
}

func TestRPMMarkerOutsidePackageRootIsAConflict(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux package ownership")
	}
	directory := t.TempDir()
	writeEvidence(t, directory, DescriptionName, InstalledDescription, 0600)
	writeEvidence(t, directory, "sidravia.rpm", "sidravia-rpm-v1\n", 0600)
	if _, err := Inspect(directory); err == nil || ErrorCode(err) != "layout_conflict" {
		t.Fatalf("foreign root: %v", err)
	}
}

func writeEvidence(t *testing.T, root, name, value string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(value), mode); err != nil {
		t.Fatal(err)
	}
}
