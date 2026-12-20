package msi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWorkspaceSharingViolation(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "msi", "operations", "operation-42")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	prior := WorkerRequest{Token: "12345678901234567890123456789012", Installation: t.TempDir()}
	data, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "operation.json")
	log := filepath.Join(dir, "worker.log")
	for _, path := range []string{spec, log} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{spec, log} {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		cleanupErr := prior.retireWorkspaces(base)
		if err := windows.CloseHandle(h); err != nil {
			t.Fatal(err)
		}
		if (cleanupErr != nil) != (path == log) {
			t.Fatalf("unexpected cleanup result for %s: %v", filepath.Base(path), cleanupErr)
		}
		if _, err := os.Stat(spec); err != nil {
			t.Fatal("lost retry key", err)
		}
	}
	if err := prior.retireWorkspaces(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("workspace retained after unlock", err)
	}
}
