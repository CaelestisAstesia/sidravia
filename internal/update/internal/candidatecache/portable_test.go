//go:build linux || windows

package candidatecache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sidravia/internal/release"
)

func TestPortableRetirement(t *testing.T) {
	base, directory := t.TempDir(), t.TempDir()
	clean := func() error { return retirePortable(t.Context(), base, directory) }
	if err := clean(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(base); err != nil || len(entries) != 0 {
		t.Fatal("created a fresh cache")
	}
	selection := release.Selection{OS: "linux", Arch: "amd64", Kind: "gui-portable", Channel: "preview", CurrentVersion: "0.7.0"}
	root := RetiredDirectory(base, directory, selection)
	name := "sidravia-v1.0.0-linux-amd64-gui-portable.tar.gz"
	candidate := release.Candidate{Version: "1.0.0", Name: name, Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("pkg"))), DownloadURL: "https://github.com/" + release.Repository + "/releases/download/v1.0.0/" + name}
	path := filepath.Join(root, "package-1", name)
	state := State{SchemaVersion: 1, Selection: selection, CheckedAt: time.Now(), Downloaded: path, Check: release.CheckResult{Candidate: &candidate}}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, []byte("pkg"))
	receipt := filepath.Join(root, stateFileName)
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	write(receipt, data)
	physical, err := filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Separator == '\\' {
		physical = strings.ToLower(physical)
	}
	key := sha256.Sum256([]byte(physical))
	op := filepath.Join(base, "operations", hex.EncodeToString(key[:]))
	current := filepath.Join(op, "current.json")
	journal := func(phase string, managed bool) {
		source := map[string]string{"id": directory, "layout": "portable", "version": "0.7.0", "buildId": "old"}
		target := map[string]string{"id": directory, "layout": "portable", "version": "1.0.0", "buildId": "new"}
		data, err := json.Marshal(map[string]any{"schemaVersion": 1, "operationId": strings.Repeat("a", 32), "phase": phase, "source": source, "target": target, "recovery": map[string]bool{"managedService": managed},
			"createdAt": state.CheckedAt, "updatedAt": state.CheckedAt, "package": map[string]any{"size": 3, "name": name, "sha256": candidate.SHA256, "candidateId": "1"},
			"manifest": []byte("manifest"), "signature": []byte("signature")})
		if err != nil {
			t.Fatal(err)
		}
		write(current, data)
	}
	blocked := func() {
		t.Helper()
		if clean() == nil {
			t.Fatal("unsafe cleanup succeeded")
		}
		for _, f := range []string{path, receipt, current} {
			if _, err := os.Stat(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, phase := range []string{"applying", "repair_required", "resume_failed", "rolled_back", "aborted", "unknown"} {
		journal(phase, false)
		blocked()
	}
	journal("completed", true)
	blocked()
	journal("completed", false)
	complete, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"buildId":"old",`, `"candidateId":"1",`} {
		partial := strings.Replace(string(complete), field, "", 1)
		if partial == string(complete) {
			t.Fatal("missing fixture field", field)
		}
		write(current, []byte(partial))
		blocked()
	}
	write(current, complete)
	for _, lock := range []string{filepath.Join(base, "github-operation.lock"), filepath.Join(op, "operation.lock")} {
		unlock, err := lockCache(lock)
		if err != nil {
			t.Fatal(err)
		}
		blocked()
		unlock()
	}
	write(path, []byte("bad"))
	blocked()
	write(path, []byte("pkg"))
	unknown := filepath.Join(root, "unrelated")
	write(unknown, []byte("keep"))
	for range 2 {
		if err := clean(); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{path, receipt} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatal("retained", f, err)
		}
	}
	for _, f := range []string{unknown, current} {
		if _, err := os.Stat(f); err != nil {
			t.Fatal(err)
		}
	}
}
