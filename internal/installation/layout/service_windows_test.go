package layout

import (
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestServiceDataPaths(t *testing.T) {
	const system = `C:\Windows`
	const profile = system + `\ServiceProfiles\Sidravia`
	const local = profile + `\AppData\Local`
	const exe = `C:\Program Files\Sidravia`
	paths, err := serviceDataPaths(system, profile, local, exe)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(local, "Sidravia")
	if paths.ConfigurationsPath != filepath.Join(root, ConfigurationsFileName) ||
		paths.RuntimeInfoPath != filepath.Join(root, "runtime.json") ||
		paths.DaemonLogPath != filepath.Join(root, "logs", "sidraviad.log") ||
		paths.InstitutionProfilesDirectory != filepath.Join(exe, "institution-profiles") {
		t.Fatal("unexpected installed service layout")
	}
	for _, other := range []string{"", `C:\Users\operator`, system + `\System32\config\systemprofile`,
		system + `\ServiceProfiles\LocalService`, system + `\ServiceProfiles\NetworkService`} {
		if _, err := serviceDataPaths(system, other, filepath.Join(other, "AppData", "Local"), exe); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected profile %q: %v", other, err)
		}
	}
	for _, other := range []string{"", `\\host\share`, `%LOCALAPPDATA%`, profile + `\AppData\Roaming`, local + `\..\Local`} {
		if _, err := serviceDataPaths(system, profile, other, exe); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected local folder %q: %v", other, err)
		}
	}
}
