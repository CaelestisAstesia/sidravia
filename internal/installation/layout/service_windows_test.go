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
	const operator = "S-1-5-21-100-200-300-1001"
	paths, err := serviceDataPaths(system, profile, local, exe, operator)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(local, "Sidravia")
	if paths.ConfigurationsPath != filepath.Join(root, "operators", operator, ConfigurationsFileName) ||
		paths.RuntimeInfoPath != filepath.Join(root, "runtime.json") ||
		paths.DaemonLogPath != filepath.Join(root, "logs", "sidraviad.log") ||
		paths.InstitutionProfilesDirectory != filepath.Join(exe, "institution-profiles") {
		t.Fatal("unexpected installed service layout")
	}
	second, err := serviceDataPaths(system, profile, local, exe, "S-1-5-21-100-200-300-1002")
	if err != nil || second.ConfigurationsPath == paths.ConfigurationsPath {
		t.Fatal("different operators must not share a catalog", err)
	}
	for _, invalid := range []string{"", "BA", operator + `\other`, "../other", operator + "\x00"} {
		if _, err := serviceDataPaths(system, profile, local, exe, invalid); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected operator %q: %v", invalid, err)
		}
	}
	for _, other := range []string{"", `C:\Users\operator`, system + `\System32\config\systemprofile`,
		system + `\ServiceProfiles\LocalService`, system + `\ServiceProfiles\NetworkService`} {
		if _, err := serviceDataPaths(system, other, filepath.Join(other, "AppData", "Local"), exe, operator); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected profile %q: %v", other, err)
		}
	}
	for _, other := range []string{"", `\\host\share`, `%LOCALAPPDATA%`, profile + `\AppData\Roaming`, local + `\..\Local`} {
		if _, err := serviceDataPaths(system, profile, other, exe, operator); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected local folder %q: %v", other, err)
		}
	}
}
