package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sidravia/internal/installation/layout"
	"testing"
)

func TestFileLocationsReadOnly(t *testing.T) {
	dir := t.TempDir()
	l := layout.Layout{ConfigurationsPath: filepath.Join(dir, "config", layout.ConfigurationsFileName), ExecutableDirectory: dir, RuntimeInfoPath: filepath.Join(dir, "runtime", "runtime.json"), DaemonLogPath: filepath.Join(dir, "logs", "sidraviad.log"), InstitutionProfilesDirectory: filepath.Join(dir, "institution-profiles")}
	list := fileLocations(l, layout.Installation{Profile: "gui"}, filepath.Join(dir, "updates"), true, false)
	var out bytes.Buffer
	if err := writeLocations(&out, list, nil, true); err != nil {
		t.Fatal(err)
	}
	var decoded []location
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || len(decoded) < 7 {
		t.Fatal(err)
	}
	for k, path := range map[string]string{"preferences": "config/preferences.json", "logs": "logs", "configurations": "config/configurations.json", "previous-configurations": "config/configurations-v5.json"} {
		out.Reset()
		if err := writeLocations(&out, list, []string{k}, false); err != nil || out.String() != filepath.Join(dir, path)+"\n" {
			t.Fatal(k, err, out.String())
		}
	}
	if err := writeLocations(&out, list, []string{"../"}, false); err == nil {
		t.Fatal("accepted unknown path")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
		t.Fatal("query wrote files")
	}
}
