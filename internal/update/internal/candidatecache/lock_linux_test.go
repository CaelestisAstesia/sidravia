package candidatecache

import (
	"os"
	"path/filepath"
	"testing"

	"sidravia/internal/release"
	"sidravia/internal/update/internal/request"
)

func TestSourceLockPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unprivileged user")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	store, failure := Open(t.TempDir(), release.Selection{Kind: "gui-rpm", Channel: "stable"})
	if failure != nil {
		t.Fatal(failure)
	}
	path := filepath.Join(store.base, "github", "operation.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0400); err != nil {
		t.Fatal(err)
	}
	run := func(Source) request.Outcome { return request.Success(nil) }
	if out := store.WithSource(t.Context(), run); out.Code != "cache_unavailable" {
		t.Fatal(out)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if out := store.WithSource(t.Context(), run); !out.OK {
		t.Fatal(out)
	}
}
