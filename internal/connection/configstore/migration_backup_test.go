package configstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/document"
	"sidravia/internal/document/securefile"
)

func legacyCatalogFixture() []byte {
	return []byte(" \n" + `{"schemaVersion":2,"configurations":[{"configurationId":"configuration-1","displayName":"Campus","institutionProfileId":"profile-1","username":"synthetic-user","password":"synthetic-password","networkBindingPolicy":{"mode":"automatically_select_latest_available"},"protocolContextOverride":null}]}` + "\n")
}

func TestCatalogMigrationRemovesOnlyItsBackupAfterSuccessfulRetry(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "configurations.json")
	historical := filepath.Join(root, ".configurations.backup-historical.json")
	original := legacyCatalogFixture()
	for _, destination := range []string{path, historical} {
		if err := os.WriteFile(destination, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	secure, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &failedMigrationStore{SecureStore: secure, fail: true}
	ctx := context.Background()
	catalog, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	assertBackups := func(want int) []string {
		t.Helper()
		paths, err := filepath.Glob(filepath.Join(root, ".configurations.backup-*.json"))
		if err != nil || len(paths) != want {
			t.Fatalf("backup count %d, want %d: %v", len(paths), want, err)
		}
		return paths
	}
	assertBackups(1)
	name := "Updated"
	update := Update{Patch: connectionconfig.Patch{DisplayName: &name}}
	if _, err := catalog.Update(ctx, "configuration-1", update); err == nil {
		t.Fatal("migration unexpectedly succeeded")
	}
	for _, backupPath := range assertBackups(2) {
		backup, err := os.ReadFile(backupPath)
		if err != nil || !bytes.Equal(backup, original) {
			t.Fatal("recovery copy is not directly restorable")
		}
	}
	store.fail = false
	if _, err := catalog.Update(ctx, "configuration-1", update); err != nil {
		t.Fatal(err)
	}
	if backups := assertBackups(1); backups[0] != historical {
		t.Fatal("historical backup did not survive migration")
	}
	if _, credential, err := catalog.Resolve(ctx, "configuration-1"); err != nil || credential.Password != "synthetic-password" {
		t.Fatal("migration lost configuration")
	}
	reopened, err := OpenCatalog(ctx, secure, path)
	if err != nil {
		t.Fatal(err)
	}
	if configuration, err := reopened.Get(ctx, "configuration-1"); err != nil || configuration.DisplayName != name {
		t.Fatal("migration did not persist the updated configuration")
	}
}

func TestCatalogBackupFailureLeavesMemoryAndOriginalDocumentUnchanged(t *testing.T) {
	store := &catalogMemoryStore{data: legacyCatalogFixture(), exists: true}
	catalog, err := OpenCatalog(context.Background(), store, filepath.Join(t.TempDir(), "configurations.json"))
	if err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), store.data...)
	store.replaceErr = document.NewFailure(document.FailureAtomicWrite, errors.New("synthetic backup failure"))
	name := "Updated"
	if _, err := catalog.Update(context.Background(), "configuration-1", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); err == nil {
		t.Fatal("write continued without a recovery copy")
	}
	got, err := catalog.Get(context.Background(), "configuration-1")
	if err != nil || got.DisplayName != "Campus" || !bytes.Equal(before, store.data) {
		t.Fatal("backup failure committed a candidate")
	}
}

func TestCatalogMigrationRejectsChangedSourceBeforeWriting(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "configurations.json")
	original := legacyCatalogFixture()
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := OpenCatalog(context.Background(), store, path)
	if err != nil {
		t.Fatal(err)
	}
	external := bytes.ReplaceAll(original, []byte("Campus"), []byte("External"))
	if err := os.WriteFile(path, external, 0600); err != nil {
		t.Fatal(err)
	}
	name := "Updated"
	if _, err := catalog.Update(context.Background(), "configuration-1", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); configurationPersistenceFailureCode(t, err) != document.FailureConflict {
		t.Fatalf("changed source not rejected: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, external) {
		t.Fatal("external source was overwritten")
	}
	backups, err := filepath.Glob(filepath.Join(root, ".configurations.backup-*.json"))
	if err != nil || len(backups) != 0 {
		t.Fatal("wrote backup after source conflict")
	}
}

type failedMigrationStore struct {
	*securefile.SecureStore
	fail                bool
	failAfterCommitRead bool
	unconfirmed         bool
	committedPath       string
}

func (s *failedMigrationStore) Read(ctx context.Context, path string, limit int64) ([]byte, bool, error) {
	if s.failAfterCommitRead && s.committedPath == path {
		return nil, false, document.NewFailure(document.FailurePermissionDenied, errors.New("synthetic read-back failure"))
	}
	return s.SecureStore.Read(ctx, path, limit)
}

func (s *failedMigrationStore) ReplaceSensitiveConfirmed(ctx context.Context, path string, data []byte, limit int64, allow bool) (bool, error) {
	if s.fail {
		return false, document.NewFailure(document.FailureAtomicWrite, errors.New("synthetic migration commit failure"))
	}
	confirmed, err := s.SecureStore.ReplaceSensitiveConfirmed(ctx, path, data, limit, allow)
	if err != nil {
		return false, err
	}
	s.committedPath = path
	return confirmed && !s.unconfirmed, nil
}

func TestFailedMigrationRetryStillChecksOriginal(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "configurations.json")
	original := legacyCatalogFixture()
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	secure, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &failedMigrationStore{SecureStore: secure, fail: true}
	catalog, err := OpenCatalog(context.Background(), store, path)
	if err != nil {
		t.Fatal(err)
	}
	name := "Candidate"
	if _, err := catalog.Update(context.Background(), "configuration-1", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); err == nil {
		t.Fatal("failed commit accepted")
	}
	changed := bytes.Replace(original, []byte("Campus"), []byte("External"), 1)
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	store.fail = false
	if _, err := catalog.Update(context.Background(), "configuration-1", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); err == nil {
		t.Fatal("retry overwrote a changed source")
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, changed) {
		t.Fatal("external edit lost")
	}
}

func TestMigrationRetainsBackupWhenCommitIsUnconfirmed(t *testing.T) {
	t.Run("read-back", func(t *testing.T) { testUnconfirmedMigration(t, true) })
	t.Run("durability", func(t *testing.T) { testUnconfirmedMigration(t, false) })
}

func testUnconfirmedMigration(t *testing.T, failReadBack bool) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "configurations.json")
	original := legacyCatalogFixture()
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	secure, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &failedMigrationStore{SecureStore: secure, failAfterCommitRead: failReadBack, unconfirmed: !failReadBack}
	ctx := context.Background()
	catalog, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	name := "Updated"
	if _, err := catalog.Update(ctx, "configuration-1", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); err != nil {
		t.Fatalf("committed update reported failure: %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(root, ".configurations.backup-*.json"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected retained recovery copy: %v", err)
	}
	if backup, err := os.ReadFile(backups[0]); err != nil || !bytes.Equal(backup, original) {
		t.Fatal("retained copy is not directly restorable")
	}
	reopened, err := OpenCatalog(ctx, secure, path)
	if err != nil {
		t.Fatal(err)
	}
	if configuration, err := reopened.Get(ctx, "configuration-1"); err != nil || configuration.DisplayName != name {
		t.Fatal("the successful replacement was not committed")
	}
}
