package main

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requireXZ(t *testing.T) {
	t.Helper()
	version, err := xzCommand("--version").Output()
	if err != nil || !strings.HasPrefix(string(version), "xz (XZ Utils) "+xzVersion+"\n") {
		t.Skip("fixed XZ encoder unavailable")
	}
}
func TestXZProducerUsesDeterministicTarAndBoundedDictionary(t *testing.T) {
	requireXZ(t)
	entries := []archiveEntry{{name: "LICENSE", data: []byte("license"), mode: 0644}}
	var previous []byte
	for _, name := range []string{"a", "b"} {
		path := filepath.Join(t.TempDir(), name+".tar.xz")
		if err := writeTarXZ(path, "root", entries); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		if previous != nil && string(data) != string(previous) {
			t.Fatal("XZ output is nondeterministic")
		}
		previous = data
		decoded, err := xzCommand("--decompress", "--stdout", "--memlimit-decompress=9MiB", "--", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(bytes.NewReader(decoded))
		h, err := tr.Next()
		if err != nil || h.Name != "root/LICENSE" {
			t.Fatal(h, err)
		}
		body, err := io.ReadAll(tr)
		if err != nil || string(body) != "license" {
			t.Fatal(string(body), err)
		}

	}
}
