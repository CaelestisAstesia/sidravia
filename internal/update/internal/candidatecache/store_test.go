package candidatecache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sidravia/internal/release"
	"sidravia/internal/update/internal/github"
	"sidravia/internal/update/internal/request"
)

func TestMutationReopensTheCacheAndKeepsTheLockWhileConsuming(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("HOME", home)
	ctx := context.Background()
	selection := release.Selection{Kind: "core-portable", Channel: "stable", CurrentVersion: "1.0.0"}
	directory := t.TempDir()
	first, failure := Open(directory, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	second, failure := Open(directory, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	if _, exists, failure := second.Read(ctx); exists || failure != nil {
		t.Fatalf("expected no initial state: exists=%v failure=%+v", exists, failure)
	}
	firstState := State{SchemaVersion: 1, Check: release.CheckResult{State: "available"}}
	if out := first.WithMutation(ctx, func(m Mutation) request.Outcome { return m.Commit(ctx, firstState, "") }); !out.OK {
		t.Fatalf("first writer did not commit: %+v", out)
	}
	out := second.WithMutation(ctx, func(m Mutation) request.Outcome {
		if m.previous.Check.State != firstState.Check.State {
			t.Errorf("second writer used stale state: %+v", m.previous)
		}
		competed := first.WithMutation(ctx, func(Mutation) request.Outcome {
			t.Error("competing writer entered while selection was in use")
			return request.Success(nil)
		})
		if competed.OK || competed.Code != "update_busy" {
			t.Errorf("competing result: %+v", competed)
		}
		return request.Success(nil)
	})
	if !out.OK {
		t.Fatalf("second writer could not consume the new state: %+v", out)
	}
}

func TestMutationPreservesVerifiedDownloadAndRetiresSupersededPackage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("HOME", home)
	ctx := context.Background()
	directory := t.TempDir()
	selection := release.Selection{Kind: release.MSIInstaller, Channel: "stable", CurrentVersion: "1.0.0"}
	store, failure := Open(directory, selection)
	if failure != nil {
		t.Fatal(failure)
	}

	writePackage := func(root, version string) (string, *release.Candidate) {
		t.Helper()
		packageDir, err := os.MkdirTemp(root, "package-")
		if err != nil {
			t.Fatal(err)
		}
		name := "setup.msi"
		content := []byte("installer fixture for " + version)
		path := filepath.Join(packageDir, name)
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		return path, &release.Candidate{
			ID: version, Version: version, Name: name, Size: int64(len(content)),
			SHA256: fmt.Sprintf("%x", sha256.Sum256(content)),
		}
	}
	stateFor := func(candidate *release.Candidate) State {
		return State{
			SchemaVersion: 1,
			Selection:     selection,
			Check:         release.CheckResult{State: "available", Candidate: candidate},
		}
	}
	mutate := func(run func(Mutation) request.Outcome) {
		t.Helper()
		if out := store.WithMutation(ctx, run); !out.OK {
			t.Fatalf("cache mutation failed: %+v", out)
		}
	}

	var firstPath string
	var firstCandidate *release.Candidate
	mutate(func(m Mutation) request.Outcome {
		firstPath, firstCandidate = writePackage(m.Root(), "1.1.0")
		state := stateFor(firstCandidate)
		state.Downloaded = firstPath
		return m.Commit(ctx, state, firstPath)
	})

	reopened, failure := Open(directory, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	store = reopened
	mutate(func(m Mutation) request.Outcome {
		state := stateFor(firstCandidate)
		if failure := m.PreserveDownload(&state); failure != nil || state.Downloaded != firstPath {
			t.Fatalf("same candidate did not retain its verified download: %+v, %+v", state, failure)
		}
		return m.Commit(ctx, state, "")
	})
	if state, exists, failure := store.Read(ctx); failure != nil || !exists || state.Downloaded != firstPath {
		t.Fatalf("reading cache lost its verified download: %+v, %v, %+v", state, exists, failure)
	}

	var nextPath string
	var nextCandidate *release.Candidate
	mutate(func(m Mutation) request.Outcome {
		nextPath, nextCandidate = writePackage(m.Root(), "1.2.0")
		state := stateFor(nextCandidate)
		if failure := m.PreserveDownload(&state); failure != nil || state.Downloaded != "" {
			t.Fatalf("a different candidate inherited the old download: %+v, %+v", state, failure)
		}
		state.Downloaded = nextPath
		return m.Commit(ctx, state, nextPath)
	})
	if _, err := os.Stat(filepath.Dir(firstPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("superseded package directory was retained: %v", err)
	}

	if err := os.WriteFile(nextPath, []byte("installer fixture for 1.2.x"), 0600); err != nil {
		t.Fatal(err)
	}
	out := store.WithMutation(ctx, func(m Mutation) request.Outcome {
		state := stateFor(nextCandidate)
		if failure := m.PreserveDownload(&state); failure != nil {
			return request.Fail(failure.Code, failure.Message, failure.Result)
		}
		return request.Success(state)
	})
	if out.OK || out.Code != "cache_invalid" {
		t.Fatalf("cache accepted a same-size replacement with different bytes: %+v", out)
	}
}

func TestSystemPackageCheckSharesBackoffWithoutReadingDeployment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("HOME", home)
	ctx := context.Background()
	store, failure := Open(t.TempDir(), release.Selection{Kind: "gui-rpm", Channel: "stable"})
	if failure != nil {
		t.Fatal(failure)
	}
	noQuery := func(Source) request.Outcome {
		t.Fatal("unexpected concurrent or rate-limited query")
		return request.Success(nil)
	}
	out := store.WithSource(ctx, func(Source) request.Outcome {
		if competing := store.WithSource(ctx, noQuery); competing.Code != "update_busy" {
			t.Fatalf("competing check: %+v", competing)
		}
		return request.Success(nil)
	})
	if !out.OK {
		t.Fatal(out)
	}
	if _, err := os.Stat(store.Root()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected deployment directory: %v", err)
	}
	path := filepath.Join(store.Root(), stateFileName)
	if err := store.secure.Replace(ctx, path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, _, failure := store.Read(ctx); failure == nil || failure.Code != "cache_invalid" {
		t.Fatalf("invalid fixture: %+v", failure)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out = store.WithSource(ctx, func(source Source) request.Outcome {
		err := &github.RateLimitError{RetryAt: time.Now().Add(time.Hour)}
		return source.SourceFailure(ctx, err, request.SourceCode(err), request.SourceMessage(err), nil)
	})
	if out.Code != "rate_limited" {
		t.Fatalf("source failed on invalid deployment: %+v", out)
	}
	if out = store.WithSource(ctx, noQuery); out.Code != "rate_limited" {
		t.Fatalf("missing backoff: %+v", out)
	}
	// Expire the actual persisted record without waiting on the wall clock.
	expired := []byte(`{"schemaVersion":1,"until":"2000-01-01T00:00:00Z"}`)
	if err := store.secure.Replace(ctx, filepath.Join(store.base, "github", "backoff.json"), expired); err != nil {
		t.Fatal(err)
	}
	if out = store.WithSource(ctx, func(Source) request.Outcome { return request.Success(nil) }); !out.OK {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(before, data) {
		t.Fatalf("deployment receipt changed: %q %v", data, err)
	}
}

func TestChangeBetweenInspectionAndLock(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"XDG_CACHE_HOME", "LOCALAPPDATA", "HOME"} {
		t.Setenv(k, home)
	}
	s, err := Open(t.TempDir(), release.Selection{Kind: "core-portable", Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if s.root != s.roots[1] {
		t.Fatal(s.root)
	}
	if e := os.MkdirAll(s.roots[0], 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(s.roots[0], stateFileName), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	s.WithMutation(t.Context(), func(m Mutation) request.Outcome { t.Fatal("stale selection"); return request.Outcome{} })
}

func TestSourceLockIOFailureAndRecovery(t *testing.T) {
	for _, name := range []string{"github", "github/operation.lock", "github-operation.lock"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			for _, key := range []string{"XDG_CACHE_HOME", "LOCALAPPDATA", "HOME"} {
				t.Setenv(key, home)
			}
			s, failure := Open(t.TempDir(), release.Selection{Kind: "gui-rpm", Channel: "stable"})
			if failure != nil {
				t.Fatal(failure)
			}
			path := filepath.Join(s.base, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if name == "github" {
				if err := os.WriteFile(path, []byte("owned"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			run := func(Source) request.Outcome { return request.Success(nil) }
			if out := s.WithSource(t.Context(), run); out.Code != "cache_unavailable" {
				t.Fatal(out)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if out := s.WithSource(t.Context(), run); !out.OK {
				t.Fatal(out)
			}
		})
	}
}
