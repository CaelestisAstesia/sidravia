//go:build linux

package shellintegration

import (
	"strings"
	"testing"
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
