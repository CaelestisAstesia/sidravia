package configstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
)

func TestActiveCatalogFallback(t *testing.T) {
	for _, tc := range []string{"v5", "v7", "alpha collision", "alpha changed", "future", "corrupt", "absent", "source changed", "target appeared"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			active, previous := filepath.Join(dir, layout.ConfigurationsFileName), filepath.Join(dir, layout.PreviousConfigurationsFileName)
			store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, _, backend, _ := newCredentialCatalogTest(t)
			old, err := OpenCatalogWithCredentials(ctx, store, previous, backend)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = old.Create(ctx, catalogTestConfiguration("a", "First"), "synthetic", false); err != nil {
				t.Fatal(err)
			}
			on, off := true, false
			if tc != "v5" {
				if _, err = old.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoLogin: &on}, false); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := os.ReadFile(previous)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "v5" {
				saved = bytes.Replace(saved, []byte(`"schemaVersion":7`), []byte(`"schemaVersion":5`), 1)
				if !bytes.Contains(saved, []byte(`"schemaVersion":5`)) {
					t.Fatal("missing v5 fixture")
				}
				if err = os.WriteFile(previous, saved, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "absent" {
				if err = os.Remove(previous); err != nil {
					t.Fatal(err)
				}
			}
			collision := map[string][]byte{"alpha collision": legacyCatalogFixture(), "alpha changed": legacyCatalogFixture(), "future": []byte(`{"schemaVersion":999,"configurations":[]}`), "corrupt": []byte("bad")}[tc]
			if collision != nil {
				if err = os.WriteFile(active, collision, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "alpha collision" {
				if _, err := OpenActiveCatalog(ctx, store, active, previous, backend, true); err == nil {
					t.Fatal("service accepted desktop alpha")
				}
			}
			c, err := OpenActiveCatalog(ctx, store, active, previous, backend, false)
			if tc == "future" || tc == "corrupt" {
				if err == nil {
					t.Fatal("unexpected fallback")
				}
				got, _ := os.ReadFile(active)
				if !bytes.Equal(got, collision) {
					t.Fatal("unexpected overwrite")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc == "source changed" || tc == "target appeared" || tc == "alpha changed" {
				file := previous
				if tc != "source changed" {
					file = active
				}
				changed := append(saved, ' ')
				if err := os.WriteFile(file, changed, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := c.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoLogin: &off}, false); err == nil {
					t.Fatal("concurrent edit ignored")
				}
				if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, changed) {
					t.Fatal("changed file overwritten")
				}
				return
			}
			if tc == "absent" {
				if len(c.records) != 0 {
					t.Fatal("expected empty catalog")
				}
				return
			}
			if c.OrdinaryAutomation() != old.OrdinaryAutomation() || c.records["a"].reference != old.records["a"].reference {
				t.Fatal("lost state")
			}
			if _, err = c.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoReconnect: &on, AutoLogin: &off}, false); err != nil {
				t.Fatal(err)
			}
			if tc == "alpha collision" {
				matches, _ := filepath.Glob(filepath.Join(dir, ".configurations.backup-*.json"))
				if len(matches) != 0 {
					t.Fatal("unexpected permanent plaintext backup", matches)
				}
			}
			current, err := os.ReadFile(active)
			if err != nil || !bytes.Contains(current, []byte(`"schemaVersion":7`)) || bytes.Contains(current, []byte("synthetic-password")) {
				t.Fatal("active catalog not replaced with version 7")
			}
			before, err := os.ReadFile(previous)
			if err != nil || !bytes.Equal(before, saved) {
				t.Fatal("fallback modified")
			}
			reopened, err := OpenActiveCatalog(ctx, store, active, previous, backend, false)
			if err != nil || reopened.OrdinaryAutomation().AutoLogin || !reopened.OrdinaryAutomation().AutoReconnect {
				t.Fatal("did not prefer active catalog", err)
			}
		})
	}
}

type interruptedAlphaStore struct {
	*securefile.SecureStore
	failure error
}

func (s *interruptedAlphaStore) ReplaceSensitive(ctx context.Context, path string, data []byte, limit int64, allow bool) error {
	if s.failure != nil {
		return s.failure
	}
	return s.SecureStore.ReplaceSensitive(ctx, path, data, limit, allow)
}

func TestAlphaReplacementOnlyOnSuccessfulDesktopCommit(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	target := filepath.Join(root, layout.ConfigurationsFileName)
	previous := filepath.Join(root, layout.PreviousConfigurationsFileName)
	original := legacyCatalogFixture()
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	secure, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &interruptedAlphaStore{SecureStore: secure, failure: errors.New("interrupted")}
	_, _, wallet, _ := newCredentialCatalogTest(t)
	c, err := OpenActiveCatalog(ctx, store, target, previous, wallet, false)
	if err != nil || len(c.records) != 0 {
		t.Fatal("unexpected alpha import", err)
	}
	off := false
	update := OrdinaryAutomationUpdate{AutoLogin: &off}
	if _, err = c.UpdateOrdinaryAutomation(ctx, update, false); !errors.Is(err, store.failure) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, original) {
		t.Fatal("lost old file after failed replacement")
	}
	store.failure = nil
	if _, err = c.UpdateOrdinaryAutomation(ctx, update, false); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenActiveCatalog(ctx, store, target, previous, wallet, false)
	if err != nil || !reopened.HasOrdinaryAutomation() || len(reopened.records) != 0 {
		t.Fatal("retry did not settle", err)
	}
	if _, err = os.Stat(filepath.Join(root, layout.AlphaBackupName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected permanent backup", err)
	}
}
