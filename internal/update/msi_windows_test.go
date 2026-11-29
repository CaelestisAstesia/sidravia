//go:build windows

package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreserveMSIWorkerFailureStoresBoundedJSON(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "update-cache")
	source := filepath.Join(t.TempDir(), "worker.log")
	line := "prepare MSI upgrade: could not confirm installed location\n"
	if err := os.WriteFile(source, []byte(strings.Repeat(line, 400)), 0600); err != nil {
		t.Fatal(err)
	}
	log, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if err := preserveMSIWorkerFailure(cache, log); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(cache, "msi-worker-last-failure.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		WorkerLog string
		Truncated bool
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if !record.Truncated || len(record.WorkerLog) != 16<<10 || !strings.HasPrefix(record.WorkerLog, line) {
		t.Fatal("failure record must retain the start of the original log and mark truncation")
	}
}
