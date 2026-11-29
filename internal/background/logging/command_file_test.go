//go:build linux || windows

package logging

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentCommandRecordsSurviveRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manager.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(daemonLogRotateThreshold); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	var writers sync.WaitGroup
	start := make(chan struct{})
	for _, entry := range []string{"command-one\n", "command-two\n"} {
		writers.Go(func() {
			<-start
			writer := commandFile{path: path, fallback: io.Discard}
			if _, err := io.WriteString(writer, entry); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	writers.Wait()
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"command-one\n", "command-two\n"} {
		if strings.Count(string(current), entry) != 1 {
			t.Fatalf("lost or duplicated %q after rotation: %q", entry, current)
		}
	}
	backup, err := os.Stat(path + ".1")
	if err != nil || backup.Size() != daemonLogRotateThreshold {
		t.Fatalf("old segment was not retained: %v", err)
	}
}
