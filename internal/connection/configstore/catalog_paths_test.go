package configstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document"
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
				if _, err := OpenActiveCatalog(ctx, store, layout.Layout{ConfigurationsPath: active, Mode: layout.ModeInstalled}, backend, true); err == nil {
					t.Fatal("service accepted desktop alpha")
				}
			}
			c, err := OpenActiveCatalog(ctx, store, layout.Layout{ConfigurationsPath: active, Mode: layout.ModeInstalled}, backend, false)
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
			reopened, err := OpenActiveCatalog(ctx, store, layout.Layout{ConfigurationsPath: active, Mode: layout.ModeInstalled}, backend, false)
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
	c, err := OpenActiveCatalog(ctx, store, layout.Layout{ConfigurationsPath: target, Mode: layout.ModeInstalled}, wallet, false)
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
	reopened, err := OpenActiveCatalog(ctx, store, layout.Layout{ConfigurationsPath: target, Mode: layout.ModeInstalled}, wallet, false)
	if err != nil || !reopened.HasOrdinaryAutomation() || len(reopened.records) != 0 {
		t.Fatal("retry did not settle", err)
	}
	if _, err = os.Stat(filepath.Join(root, layout.AlphaBackupName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected permanent backup", err)
	}
}

func TestPortableCredentialScopeAndDefaults(t *testing.T) {
	ctx := t.Context()
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, wallet, _ := newCredentialCatalogTest(t)
	open := func(path string) *Catalog {
		c, err := OpenActiveCatalog(ctx, store, layout.Layout{Mode: layout.ModePortable, ConfigurationsPath: path}, wallet, false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	source := filepath.Join(t.TempDir(), layout.ConfigurationsFileName)
	copyPath := filepath.Join(t.TempDir(), layout.ConfigurationsFileName)
	c := open(source)
	if _, err = c.Create(ctx, credentialConfig(), "plain", false); err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, open(source), StoragePlaintext, "plain")
	if wallet.putCalls != 0 {
		t.Fatal("unexpected wallet write")
	}
	wallet.putErr = credentialstore.CodeNoProvider
	if _, err = c.SetPasswordWithStorage(ctx, "campus", "secret", false, StorageKeyring); !errors.Is(err, credentialstore.CodeUnavailable) {
		t.Fatal(err)
	}
	assertStoredPassword(t, open(source), StoragePlaintext, "plain")
	wallet.putErr = nil
	if _, err = c.SetPasswordWithStorage(ctx, "campus", "secret", false, StorageKeyring); err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, open(source), StorageKeyring, "secret")
	original := wallet.lastWritten
	data, err := os.ReadFile(source)
	if err != nil || bytes.Contains(data, []byte("secret")) || bytes.Contains(data, []byte(original)) {
		t.Fatal("portable keyring scope leaked")
	}
	if err = os.WriteFile(copyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	other := open(copyPath)
	if _, _, err = other.Resolve(ctx, "campus"); !errors.Is(err, credentialstore.CodeMissing) {
		t.Fatal("copy reused original", err)
	}
	wallet.onDelete = func(ref credentialstore.Reference) {
		if ref == original {
			t.Fatal("copy retired original")
		}
	}
	if _, err = other.SetPassword(ctx, "campus", "replacement", false); err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, open(copyPath), StorageKeyring, "replacement")
	assertStoredPassword(t, open(source), StorageKeyring, "secret")
	if err = other.Delete(ctx, "campus", currentCatalogVersion(t, other, "campus")); err != nil {
		t.Fatal(err)
	}
	if len(wallet.items) != 1 || string(wallet.items[original]) != "secret" {
		t.Fatal("unexpected wallet state")
	}
}

func TestRecoveryChecksFallbackBeforeDeleting(t *testing.T) {
	ctx := t.Context()
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, wallet, _ := newCredentialCatalogTest(t)
	paths := layout.Layout{Mode: layout.ModeInstalled, ConfigurationsPath: filepath.Join(t.TempDir(), layout.ConfigurationsFileName)}
	previous := paths.PreviousCatalog(false)
	c, err := OpenCatalogWithCredentials(ctx, store, previous, wallet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Create(ctx, credentialConfig(), "secret", false); err != nil {
		t.Fatal(err)
	}
	active, err := os.ReadFile(previous)
	if err != nil {
		t.Fatal(err)
	}
	wallet.deleteErr = credentialstore.CodeLocked
	if err = c.Delete(ctx, "campus", currentCatalogVersion(t, c, "campus")); err != nil {
		t.Fatal(err)
	}
	pending, err := OpenActiveCatalog(ctx, store, paths, wallet, false)
	if err != nil || len(pending.credentialCleanup) != 1 {
		t.Fatal("missing pending entry", err)
	}
	if err = os.WriteFile(paths.ConfigurationsPath, active, 0600); err != nil {
		t.Fatal(err)
	}
	wallet.deleteErr = nil
	wallet.onDelete = func(credentialstore.Reference) { t.Fatal("deleted before checking for conflicting file") }
	if err = pending.RecoverCredentials(ctx); !credentialTestDocumentFailure(err, document.FailureConflict) {
		t.Fatal(err)
	}
	reopened, err := OpenActiveCatalog(ctx, store, paths, wallet, false)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, reopened, StorageKeyring, "secret")
}

func TestPortableCopiedReservationsDoNotBlockNewWrites(t *testing.T) {
	ctx := t.Context()
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, wallet, _ := newCredentialCatalogTest(t)
	open := func(dir string) *Catalog {
		paths := layout.Layout{Mode: layout.ModePortable, ConfigurationsPath: filepath.Join(dir, layout.ConfigurationsFileName)}
		c, err := OpenActiveCatalog(ctx, store, paths, wallet, false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	original, copyDir := t.TempDir(), t.TempDir()
	source := open(original)
	// A pre-scope reservation must remain inert even at the original path.
	const legacy credentialstore.Reference = "0123456789abcdef0123456789abcdef"
	entries := []credentialCleanup{{Reference: legacy, WriteUncertain: true}}
	for range maxUncertainCredentialWrites {
		ref, err := newConfigurationVersion()
		if err != nil {
			t.Fatal(err)
		}
		entries = source.appendCredentialCleanup(entries, credentialstore.Reference(ref), true)
	}
	if err = source.commitCatalog(ctx, source.records, entries, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(source.path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(copyDir, layout.ConfigurationsFileName), data, 0600); err != nil {
		t.Fatal(err)
	}
	wallet.onDelete = func(credentialstore.Reference) { t.Fatal("scheduled a foreign reservation") }
	other := open(copyDir)
	if err = other.RecoverCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = other.CreateWithStorage(ctx, credentialConfig(), "replacement", CreateOptions{StorageMode: StorageKeyring}); err != nil {
		t.Fatal(err)
	}
	if len(open(copyDir).foreignCleanup) != len(entries) {
		t.Fatal("dropped original journal")
	}
	originalCatalog := open(original)
	if len(originalCatalog.foreignCleanup) != 1 || originalCatalog.foreignCleanup[0].Reference != legacy {
		t.Fatal("legacy reservation became active")
	}
	wallet.onDelete = nil
	if _, err = originalCatalog.CreateWithStorage(ctx, credentialConfig(), "original", CreateOptions{StorageMode: StorageKeyring}); !errors.Is(err, ErrCredentialCleanupPending) {
		t.Fatal("lost original uncertain write limit", err)
	}
}
