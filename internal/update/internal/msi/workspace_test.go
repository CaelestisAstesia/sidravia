package msi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
)

func TestRetireWorkspaces(t *testing.T) {
	base := t.TempDir()
	prior := WorkerRequest{Installation: t.TempDir(), Token: "12345678901234567890123456789012", Candidate: release.Candidate{Name: "setup.msi"}, Manifest: []byte("manifest"), Signature: []byte("signature")}
	old := candidatecache.RetiredDirectory(base, prior.Installation, release.Selection{Kind: release.MSIInstaller, Channel: "preview"})
	for _, parent := range []string{old, filepath.Join(base, "msi", "operations")} {
		prefix := "operation-"
		if parent == old {
			prefix = "msi-apply-"
		}
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		makeWorker := func(request WorkerRequest, names ...string) string {
			t.Helper()
			dir, err := os.MkdirTemp(parent, prefix)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range append(names, "operation.json") {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			return dir
		}
		incomplete := makeWorker(prior, "worker.log")
		if err := os.WriteFile(filepath.Join(incomplete, "operation.json"), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		other := prior
		other.Token = "another"
		active := makeWorker(other, "worker.log")
		other = prior
		other.Signature = []byte("different")
		wrong := makeWorker(other, "worker.log")
		unknown := makeWorker(prior, "worker.log", "unowned")
		for i := range 6 {
			if i > 0 {
				prior.Token = string(rune('a'+i)) + prior.Token[1:]
			}
			dir := makeWorker(prior, "sidravia-msi-worker.exe", "installation.log", "cleanup.log", "worker.log")
			if i == 0 {
				if err := os.Remove(filepath.Join(dir, "sidravia-msi-worker.exe")); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := prior.retireWorkspaces(base); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("worker not retired", err)
			}
		}
		for _, dir := range []string{active, wrong, unknown, incomplete} {
			if _, err := os.Stat(filepath.Join(dir, "worker.log")); err != nil {
				t.Fatal("unrelated worker modified", err)
			}
		}
	}
}
