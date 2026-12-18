package layout

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMaintenanceGenerations(t *testing.T) {
	dir := t.TempDir()
	l := Layout{RuntimeInfoPath: filepath.Join(dir, "runtime.json")}
	current, old := l.SessionRecoveryPath(), l.PreviousSessionRecoveryPath()
	if got, e := MaintenanceRecord(current, old); e != nil || got != current {
		t.Fatal(got, e)
	}
	if e := os.WriteFile(old, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	if got, e := MaintenanceRecord(current, old); e != nil || got != old {
		t.Fatal(got, e)
	}
	if e := os.WriteFile(current, []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := MaintenanceRecord(current, old); !errors.Is(e, os.ErrExist) {
		t.Fatal("two generations must conflict", e)
	}
}
