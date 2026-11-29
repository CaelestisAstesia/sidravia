//go:build linux

package shellintegration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	productlayout "sidravia/internal/installation/layout"
)

func TestPackagedDesktopEntryMatchesCleanupAndPreservesWindowPreference(t *testing.T) {
	for _, manager := range []string{"rpm", "deb"} {
		t.Run(manager, func(t *testing.T) {
			s := DesktopStartup{Directory: "/installed/sidravia", Package: manager}
			entry := s.render(StartupGUI, "gui-runtime", true, false, false)
			if !strings.Contains(entry, "\nTryExec=/installed/sidravia/sidravia_gui\n") ||
				strings.Contains(entry, "--start-hidden") ||
				!ownsPackageDesktopEntry(entry, "", s.Directory) {
				t.Fatalf("inconsistent packaged GUI startup entry: %q", entry)
			}
			legacy := s.render(StartupGUI, "", false, true, true)
			if !ownsPackageDesktopEntry(legacy, "", s.Directory) ||
				ownsPackageDesktopEntry(strings.Replace(legacy, "sidravia_gui", "other_gui", 1), "", s.Directory) {
				t.Fatal("cleanup did not recognize exact legacy ownership")
			}
		})
	}
}

func TestCorePackageCommandLinksDoNotRequireGUI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	layout := productlayout.Layout{ExecutableDirectory: dir, Mode: productlayout.ModePortable}
	for _, name := range coreLinuxCommands {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, check := range []struct {
		op               Operation
		enabled, changed bool
	}{
		{EnablePath, true, true},
		{EnablePath, true, false},
		{DisablePath, false, true},
		{DisablePath, false, false},
	} {
		enabled, supported, changed, _, err := LinuxCommandLinks(layout, check.op)
		if err != nil || !supported || enabled != check.enabled || changed != check.changed {
			t.Fatalf("%s: enabled=%v supported=%v changed=%v error=%v", check.op, enabled, supported, changed, err)
		}
	}
}
