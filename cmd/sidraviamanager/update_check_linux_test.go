package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"sidravia/internal/installation/layout"
)

func TestUpdateCheckRejectsSealedProductWithoutCTL(t *testing.T) {
	product := t.TempDir()
	manager := filepath.Join(product, "sidraviamanager")
	if output, err := exec.Command("go", "build", "-o", manager, ".").CombinedOutput(); err != nil {
		t.Fatalf("build manager: %v\n%s", err, output)
	}
	for name, data := range map[string]string{
		layout.DescriptionName: layout.PortableGUIDescription,
		"sidravia.update":      "",
	} {
		if err := os.WriteFile(filepath.Join(product, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("PATH", product)
	cmd := exec.Command(manager, "update", "check")
	output, err := cmd.Output()
	var response struct {
		SchemaVersion int
		OK            bool
		Code          string
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || err == nil ||
		json.Unmarshal(bytes.TrimSpace(output), &response) != nil || response.OK ||
		response.SchemaVersion != 1 || response.Code != "maintenance_active" {
		t.Fatalf("unexpected rejection: %s (%v)", output, err)
	}
	if entries, err := os.ReadDir(cache); err != nil || len(entries) != 0 {
		t.Fatalf("cache changed: %v (%v)", entries, err)
	}
}
