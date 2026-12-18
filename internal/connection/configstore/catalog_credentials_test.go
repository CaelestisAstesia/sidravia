package configstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document"
	"sidravia/internal/document/securefile"
)

type credentialMemoryBackend struct {
	items       map[credentialstore.Reference][]byte
	readErr     error
	putErr      error
	deleteErr   error
	putCalls    int
	lastWritten credentialstore.Reference
	onDelete    func(credentialstore.Reference)
	onPut       func()
	onWait      func(context.Context, credentialstore.Reference) error
}

func (backend *credentialMemoryBackend) Read(_ context.Context, ref credentialstore.Reference) ([]byte, error) {
	if backend.readErr != nil {
		return nil, backend.readErr
	}
	data, found := backend.items[ref]
	if !found {
		return nil, credentialstore.CodeMissing
	}
	return bytes.Clone(data), nil
}

func (backend *credentialMemoryBackend) Put(_ context.Context, ref credentialstore.Reference, secret []byte) error {
	backend.putCalls++
	backend.lastWritten = ref
	if backend.onPut != nil {
		backend.onPut()
	}
	if backend.putErr != nil {
		return backend.putErr
	}
	backend.items[ref] = bytes.Clone(secret)
	return nil
}

func (backend *credentialMemoryBackend) Delete(_ context.Context, ref credentialstore.Reference) error {
	if backend.onDelete != nil {
		backend.onDelete(ref)
	}
	if backend.deleteErr != nil {
		return backend.deleteErr
	}
	if _, found := backend.items[ref]; !found {
		return credentialstore.CodeMissing
	}
	delete(backend.items, ref)
	return nil
}

func (backend *credentialMemoryBackend) Unlock(context.Context, credentialstore.Reference) error {
	return nil
}

func (backend *credentialMemoryBackend) WaitForChange(ctx context.Context, ref credentialstore.Reference) error {
	return backend.onWait(ctx, ref)
}

type protectedCatalogStore struct {
	catalogMemoryStore
	unprotected    bool
	allowedRelaxed bool
	failAfter      int
	failAt         error
}

func (store *protectedCatalogStore) ProtectionStatus() securefile.ProtectionStatus {
	if store.unprotected {
		return securefile.ProtectionUnprotected
	}
	return securefile.ProtectionProtected
}

func (store *protectedCatalogStore) ReplaceSensitive(ctx context.Context, path string, data []byte, max int64, allow bool) error {
	store.allowedRelaxed = store.allowedRelaxed || allow
	if err := ctx.Err(); err != nil {
		return err
	}
	if store.failAt != nil && store.replaceCalls == store.failAfter {
		return store.failAt
	}
	return store.catalogMemoryStore.ReplaceSensitive(ctx, path, data, max, allow)
}

func newCredentialCatalogTest(t *testing.T) (*Catalog, *protectedCatalogStore, *credentialMemoryBackend, string) {
	t.Helper()
	store := &protectedCatalogStore{}
	backend := &credentialMemoryBackend{items: make(map[credentialstore.Reference][]byte)}
	path := filepath.Join(t.TempDir(), "private-configurations.json")
	catalog, err := OpenCatalogWithCredentials(t.Context(), store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	return catalog, store, backend, path
}

func credentialConfig() connectionconfig.Configuration {
	return catalogTestConfiguration("campus", "Campus")
}

func assertStoredPassword(t *testing.T, catalog *Catalog, mode StorageMode, want string) {
	t.Helper()
	if got, err := catalog.CredentialStorage(t.Context(), "campus"); got != mode || err != nil {
		t.Fatalf("storage = %q, %v; want %q", got, err, mode)
	}
	_, credential, err := catalog.Resolve(t.Context(), "campus")
	if err != nil || credential.Password != want {
		t.Fatalf("stored password mismatch, err=%v", err)
	}
}

func TestCredentialCatalogSwitchKeepsOldReferenceUntilPublish(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	if _, err := catalog.Create(ctx, credentialConfig(), "old-synthetic-secret", true); err != nil {
		t.Fatal(err)
	}
	oldRef := backend.lastWritten
	assertStoredPassword(t, catalog, StorageKeyring, "old-synthetic-secret")
	if !oldRef.Valid() || bytes.Contains(store.data, []byte("old-synthetic-secret")) || store.allowedRelaxed {
		t.Fatal("keyring save leaked a plaintext value or relaxed file protection")
	}

	name := "campus renamed"
	if _, err := catalog.Update(ctx, "campus", Update{Patch: connectionconfig.Patch{DisplayName: &name}}); err != nil {
		t.Fatal(err)
	}
	if backend.putCalls != 1 || catalog.records["campus"].reference != oldRef {
		t.Fatal("metadata edit changed the credential")
	}

	backend.onDelete = func(ref credentialstore.Reference) {
		records, cleanup, _, err := decodeCatalog(store.data, true)
		if err != nil || ref != oldRef || records["campus"].reference != "" ||
			len(cleanup) != 1 || cleanup[0].Reference != oldRef {
			t.Fatal("credential retirement preceded the durable plaintext commit")
		}
	}
	backend.deleteErr = credentialstore.CodeLocked
	if _, err := catalog.SetPasswordWithStorage(ctx, "campus", "new-synthetic-secret", true, StoragePlaintext); err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, catalog, StoragePlaintext, "new-synthetic-secret")
	if store.allowedRelaxed || len(catalog.credentialCleanup) != 1 || backend.putCalls != 1 {
		t.Fatal("explicit protected plaintext touched the wallet or lost retirement work")
	}

	backend.deleteErr = nil
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.RecoverCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if len(backend.items) != 0 || len(reopened.credentialCleanup) != 0 {
		t.Fatal("recovery did not retire the old credential")
	}
	assertStoredPassword(t, reopened, StoragePlaintext, "new-synthetic-secret")
}

func TestCredentialCatalogCommitFailureKeepsPlaintextAndRecoversNewKeyringEntry(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	if _, err := catalog.CreateWithStorage(ctx, credentialConfig(), "original", CreateOptions{AllowInsecureStorage: false, StorageMode: StoragePlaintext}); err != nil {
		t.Fatal(err)
	}
	expected := errors.New("atomic replace failed")
	store.failAt = expected
	store.failAfter = store.replaceCalls + 1
	if _, err := catalog.SetPassword(ctx, "campus", "replacement", false); !errors.Is(err, expected) {
		t.Fatalf("password update = %v", err)
	}
	assertStoredPassword(t, catalog, StoragePlaintext, "original")
	if len(backend.items) != 1 {
		t.Fatal("fixture did not leave a new item after a failed pointer commit")
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, reopened, StoragePlaintext, "original")
	store.failAt = nil
	if err := reopened.RecoverCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if len(backend.items) != 0 || len(reopened.credentialCleanup) != 0 {
		t.Fatal("failed transaction was not recovered")
	}
	if _, err := reopened.SetPasswordWithStorage(ctx, "campus", "final", false, StorageKeyring); err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, reopened, StorageKeyring, "final")
	if bytes.Contains(store.data, []byte("original")) || bytes.Contains(store.data, []byte("final")) {
		t.Fatal("wallet publication retained plaintext")
	}
}

func TestCredentialCatalogFallsBackOnlyForUnspecifiedModeAndNoProvider(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    StorageMode
		putErr  credentialstore.Code
		wantErr error
	}{
		{"default-no-provider", "", credentialstore.CodeNoProvider, nil},
		{"selected-keyring-no-provider", StorageKeyring, credentialstore.CodeNoProvider, nil},
		{"locked", "", credentialstore.CodeLocked, credentialstore.CodeLocked},
		{"unavailable", "", credentialstore.CodeUnavailable, credentialstore.CodeUnavailable},
		{"helper-failure", "", credentialstore.CodeHelperFailure, credentialstore.CodeHelperFailure},
		{"unsupported", "", credentialstore.CodeUnsupported, credentialstore.CodeUnsupported},
		{"timeout", "", credentialstore.CodeTimeout, credentialstore.CodeTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog, store, backend, _ := newCredentialCatalogTest(t)
			backend.putErr = tc.putErr
			if _, err := catalog.CreateWithStorage(t.Context(), credentialConfig(), "synthetic-secret", CreateOptions{AllowInsecureStorage: true, StorageMode: tc.mode}); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CreateWithStorage() = %v; want %v", err, tc.wantErr)
			}
			if store.allowedRelaxed {
				t.Fatal("formal storage relaxed permissions")
			}
			if tc.wantErr == nil {
				assertStoredPassword(t, catalog, StoragePlaintext, "synthetic-secret")
			} else if bytes.Contains(store.data, []byte("synthetic-secret")) || len(catalog.records) != 0 {
				t.Fatal("failed wallet write created a plaintext record")
			}
		})
	}
}

func TestCredentialCatalogRetainsUncertainReferenceUntilLatePutCanBeDeleted(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	backend.putErr = credentialstore.CodeTimeout
	if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-late-write", false); !errors.Is(err, credentialstore.CodeTimeout) {
		t.Fatal(err)
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.RecoverCredentials(ctx); !errors.Is(err, ErrCredentialCleanupPending) {
		t.Fatalf("uncertain cleanup = %v; want pending", err)
	}
	if len(reopened.credentialCleanup) != 1 {
		t.Fatal("missing item prematurely removed a pending write reference")
	}
	backend.items[backend.lastWritten] = []byte("synthetic-late-write")
	if err := reopened.RecoverCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if len(reopened.credentialCleanup) != 0 || len(backend.items) != 0 || len(reopened.records) != 0 {
		t.Fatal("recovery did not remove the delayed wallet write")
	}
}

func TestCredentialCatalogRejectsAlphaAndUnprotectedFiles(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	store.unprotected = true
	if _, err := catalog.CreateWithStorage(t.Context(), credentialConfig(), "synthetic-secret", CreateOptions{AllowInsecureStorage: true, StorageMode: StoragePlaintext}); !credentialTestDocumentFailure(err, document.FailurePermissionDenied) {
		t.Fatalf("plaintext commit = %v", err)
	}
	if store.replaceCalls != 0 {
		t.Fatal("wrote to an unprotected file")
	}
	store.unprotected = false
	store.exists = true
	store.data = []byte(`{"schemaVersion":4,"configurations":[]}`)
	if _, err := OpenCatalogWithCredentials(t.Context(), store, path, backend); !credentialTestDocumentFailure(err, document.FailureUnsupportedSchemaVersion) {
		t.Fatalf("formal catalog open read Alpha schema: %v", err)
	}
	if store.replaceCalls != 0 {
		t.Fatal("opening Alpha data changed it")
	}
}

func TestCredentialCatalogWaitDoesNotHoldCatalogLock(t *testing.T) {
	catalog, _, backend, _ := newCredentialCatalogTest(t)
	ctx := t.Context()
	if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-secret", false); err != nil {
		t.Fatal(err)
	}
	version, err := catalog.Version(ctx, "campus")
	if err != nil {
		t.Fatal(err)
	}
	backend.onWait = func(ctx context.Context, ref credentialstore.Reference) error {
		if ref != backend.lastWritten {
			return errors.New("wait targeted the wrong reference")
		}
		_, err := catalog.Version(ctx, "campus")
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- catalog.WaitCredentialChange(ctx, "campus", version) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait held the catalog lock")
	}
	if err := catalog.WaitCredentialChange(ctx, "campus", "old-version"); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("watch accepted a stale edit version: %v", err)
	}
	backend.onWait = func(ctx context.Context, _ credentialstore.Reference) error {
		name := "changed during wait"
		_, err := catalog.Update(ctx, "campus", Update{Patch: connectionconfig.Patch{DisplayName: &name}})
		return err
	}
	if err := catalog.WaitCredentialChange(ctx, "campus", version); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("watch returned a successful wake for an edited configuration: %v", err)
	}
}

func TestCredentialCatalogDeleteCommitsBeforeCredentialCleanup(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-deleted", false); err != nil {
		t.Fatal(err)
	}
	ref := backend.lastWritten
	version, err := catalog.Version(ctx, "campus")
	if err != nil {
		t.Fatal(err)
	}
	backend.onDelete = func(deleteRef credentialstore.Reference) {
		records, cleanup, _, err := decodeCatalog(store.data, true)
		if err != nil || deleteRef != ref || len(records) != 0 || len(cleanup) != 1 || cleanup[0].Reference != ref {
			t.Fatal("wallet cleanup attempted before configuration deletion became durable")
		}
	}
	backend.deleteErr = credentialstore.CodeLocked
	if err := catalog.Delete(ctx, "campus", version); err != nil {
		t.Fatal(err)
	}
	if len(backend.items) != 1 {
		t.Fatal("fixture did not retain the locked wallet item")
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	backend.deleteErr = nil
	delete(backend.items, ref) // the wallet item vanished before idempotent recovery
	if err := reopened.RecoverCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if len(reopened.records) != 0 || len(reopened.credentialCleanup) != 0 {
		t.Fatal("delete recovery did not settle an already removed wallet item")
	}
}

func TestCredentialCatalogRejectsAmbiguousPrivateFields(t *testing.T) {
	catalog, store, backend, _ := newCredentialCatalogTest(t)
	if _, err := catalog.Create(t.Context(), credentialConfig(), "synthetic-secret", false); err != nil {
		t.Fatal(err)
	}
	for _, value := range [][]byte{
		bytes.Replace(store.data, []byte(`"credentialReference":`), []byte(`"password":null,"credentialReference":`), 1),
		bytes.Replace(store.data, []byte(`"credentialReference":`), []byte(`"CredentialReference":`), 1),
		bytes.Replace(store.data, []byte(`"credentialCleanup":[]`), []byte(`"credentialCleanup":[{"reference":"`+string(backend.lastWritten)+`"}]`), 1),
		bytes.Replace(store.data, []byte(`"credentialCleanup":[]`), []byte(`"credentialCleanup":[{"reference":"0123456789abcdef0123456789abcdef","WriteUncertain":true}]`), 1),
	} {
		if bytes.Equal(value, store.data) {
			t.Fatal("invalid test fixture")
		}
		if _, _, _, err := decodeCatalog(value, true); !credentialTestDocumentFailure(err, document.FailureInvalidDocument) {
			t.Fatalf("malformed credential catalog was accepted: %v", err)
		}
	}
}

func TestClearConfigurationsPersistsPendingReferencesBeforeWalletCleanup(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	for _, id := range []string{"campus", "second", "third", "fourth", "fifth"} {
		if _, err := catalog.Create(ctx, catalogTestConfiguration(connectionconfig.ID(id), id), "synthetic-password", false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := catalog.CreateWithStorage(ctx, catalogTestConfiguration("plain", "Plain"), "synthetic-plaintext", CreateOptions{AllowInsecureStorage: false, StorageMode: StoragePlaintext}); err != nil {
		t.Fatal(err)
	}
	backend.onDelete = func(deleteRef credentialstore.Reference) {
		records, pending, _, err := decodeCatalog(store.data, true)
		if err != nil || len(records) != 0 || len(pending) != 5 {
			t.Fatal("wallet cleanup started before the cleared catalog and every pending reference were durable")
		}
		for _, entry := range pending {
			if entry.Reference == deleteRef {
				return
			}
		}
		t.Fatal("wallet cleanup attempted an unrecorded reference")
	}
	backend.deleteErr = credentialstore.CodeLocked
	if err := ClearConfigurations(ctx, catalog); !errors.Is(err, ErrCredentialCleanupPending) || !errors.Is(err, credentialstore.CodeLocked) {
		t.Fatalf("locked wallet outcome = %v", err)
	}
	if len(backend.items) != 5 || bytes.Contains(store.data, []byte("synthetic-plaintext")) {
		t.Fatal("locked cleanup changed wallet items or retained plaintext in the catalog")
	}

	firstPending := catalog.credentialCleanup[0].Reference
	checkDurableReferences := backend.onDelete
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	backend.onDelete = func(ref credentialstore.Reference) {
		checkDurableReferences(ref)
		if ref != firstPending {
			t.Fatal("explicit retry did not start at the head of the durable queue")
		}
		cancel()
	}
	if err := ClearConfigurations(interrupted, catalog); !errors.Is(err, ErrCredentialCleanupPending) || !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted cleanup outcome = %v", err)
	}

	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.credentialCleanup[0].Reference == firstPending || reopened.credentialCleanup[4].Reference != firstPending {
		t.Fatal("interrupted attempt did not move to the back of the queue across reopen")
	}
	backend.onDelete = checkDurableReferences
	backend.deleteErr = nil
	if err := ClearConfigurations(ctx, reopened); err != nil {
		t.Fatal(err)
	}
	if err := ClearConfigurations(ctx, reopened); err != nil || len(backend.items) != 0 || len(reopened.credentialCleanup) != 0 {
		t.Fatalf("repeated cleanup left pending work: %v", err)
	}
}

func TestCredentialCatalogKeepsWalletReferencesWhenProviderDisappears(t *testing.T) {
	catalog, store, backend, _ := newCredentialCatalogTest(t)
	ctx := t.Context()
	if _, err := catalog.Create(ctx, credentialConfig(), "old-wallet-secret", false); err != nil {
		t.Fatal(err)
	}
	before := bytes.Clone(store.data)
	backend.readErr = credentialstore.CodeNoProvider
	backend.putErr = credentialstore.CodeNoProvider
	_, _, err := catalog.Resolve(ctx, "campus")
	if !errors.Is(err, credentialstore.CodeUnavailable) || errors.Is(err, credentialstore.CodeNoProvider) {
		t.Fatalf("existing-wallet read = %v", err)
	}
	if _, err := catalog.SetPassword(ctx, "campus", "replacement", false); !errors.Is(err, credentialstore.CodeUnavailable) {
		t.Fatalf("existing-wallet save = %v", err)
	}
	other := catalogTestConfiguration("another", "Another")
	if _, err := catalog.Create(ctx, other, "other-secret", false); !errors.Is(err, credentialstore.CodeUnavailable) {
		t.Fatalf("second save with known system wallet = %v", err)
	}
	if !bytes.Equal(before, store.data) || len(catalog.credentialCleanup) != 0 {
		t.Fatal("wallet disappearance modified committed credential records")
	}
	backend.readErr = nil
	assertStoredPassword(t, catalog, StorageKeyring, "old-wallet-secret")
}

func TestCredentialCatalogDiscardsKnownUndispatchedWritesEvenOnCancellation(t *testing.T) {
	catalog, store, backend, _ := newCredentialCatalogTest(t)
	for range maxUncertainCredentialWrites + 1 {
		ctx, cancel := context.WithCancel(t.Context())
		backend.onPut = cancel
		backend.putErr = errors.Join(credentialstore.CodeCanceled, credentialstore.ErrOperationNotStarted)
		if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-secret", false); !errors.Is(err, credentialstore.CodeCanceled) {
			t.Fatalf("known undispatched save = %v", err)
		}
		cancel()
	}
	if len(catalog.credentialCleanup) != 0 || len(catalog.records) != 0 || bytes.Contains(store.data, []byte("synthetic-secret")) {
		t.Fatal("known undispatched saves left credentials or reservations")
	}
}

func TestCredentialCatalogBoundsUncertainWritesAndSignalsRecovery(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	wake := catalog.CredentialCleanupWake()
	if wake == nil {
		t.Fatal("credential catalog omitted recovery wake")
	}
	backend.putErr = credentialstore.CodeTimeout
	for range maxUncertainCredentialWrites {
		if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-secret", false); !errors.Is(err, credentialstore.CodeTimeout) {
			t.Fatalf("uncertain save = %v", err)
		}
	}
	if _, err := catalog.Create(ctx, credentialConfig(), "synthetic-secret", false); !errors.Is(err, ErrCredentialCleanupPending) {
		t.Fatalf("bounded save = %v", err)
	}
	if backend.putCalls != maxUncertainCredentialWrites || len(catalog.credentialCleanup) != maxUncertainCredentialWrites {
		t.Fatal("unresolved writes exceeded their durable budget")
	}
	select {
	case <-wake:
	default:
		t.Fatal("durable cleanup did not wake recovery")
	}
	select {
	case <-wake:
		t.Fatal("repeated writes did not coalesce their wake")
	default:
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-reopened.CredentialCleanupWake():
	default:
		t.Fatal("startup with existing cleanup did not wake recovery")
	}
	first := reopened.credentialCleanup[0].Reference
	backend.onWait = func(ctx context.Context, reference credentialstore.Reference) error {
		if reference != first {
			return errors.New("unexpected recovery watch target")
		}
		_, err := reopened.List(ctx)
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- reopened.WaitForCredentialCleanupChange(ctx) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cleanup watcher held the catalog lock")
	}
	if _, err := reopened.CreateWithStorage(ctx, credentialConfig(), "synthetic-secret", CreateOptions{AllowInsecureStorage: false, StorageMode: StoragePlaintext}); err != nil {
		t.Fatalf("protected plaintext while wallet recovery backlog is full: %v", err)
	}
}

func credentialTestDocumentFailure(err error, code document.FailureCode) bool {
	var failure *document.Failure
	return errors.As(err, &failure) && failure.Code() == code
}

func TestCredentialCleanupPendingRemainsRetryableWhileWalletLocked(t *testing.T) {
	catalog, _, backend, _ := newCredentialCatalogTest(t)
	ref := credentialstore.Reference("0123456789abcdef0123456789abcdef")
	backend.deleteErr = credentialstore.CodeLocked
	if err := catalog.commitCatalog(t.Context(), catalog.records, []credentialCleanup{{Reference: ref}}, false); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RecoverCredentials(t.Context()); !errors.Is(err, ErrCredentialCleanupPending) || !errors.Is(err, credentialstore.CodeLocked) {
		t.Fatalf("unresolved cleanup did not retain both outcomes: %v", err)
	}
}

func TestCredentialCleanupPersistsSuccessBeforeAnotherDeleteTimesOut(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	first := credentialstore.Reference("0123456789abcdef0123456789abcdef")
	second := credentialstore.Reference("1123456789abcdef0123456789abcdef")
	if err := catalog.commitCatalog(t.Context(), catalog.records, []credentialCleanup{
		{Reference: first, WriteUncertain: true}, {Reference: second, WriteUncertain: true},
	}, false); err != nil {
		t.Fatal(err)
	}
	backend.items[first] = []byte("test-only")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	backend.onDelete = func(ref credentialstore.Reference) {
		if ref == second {
			cancel()
			backend.deleteErr = credentialstore.CodeTimeout
		}
	}
	if err := catalog.RecoverCredentials(ctx); !errors.Is(err, ErrCredentialCleanupPending) || !errors.Is(err, credentialstore.CodeTimeout) {
		t.Fatalf("partial cleanup lost its outcome: %v", err)
	}
	reopened, err := OpenCatalogWithCredentials(t.Context(), store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.credentialCleanup) != 1 || reopened.credentialCleanup[0].Reference != second {
		t.Fatal("successful deletion was forgotten when another deletion timed out")
	}
}

type failingCleanupStore struct {
	securefile.SensitiveStore
	path string
	err  error
}

func (store *failingCleanupStore) ReplaceSensitive(ctx context.Context, path string, data []byte, maximum int64, allowUnprotected bool) error {
	if path == store.path && store.err != nil {
		return store.err
	}
	return store.SensitiveStore.ReplaceSensitive(ctx, path, data, maximum, allowUnprotected)
}

func TestClearConfigurationsKeepsSharedCredentialAfterLaterCommitFailure(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		stage func(context.Context, *testing.T, *Catalog, *credentialMemoryBackend)
	}{
		{name: "shared active in both catalogs"},
		{
			name: "shared already pending in first catalog",
			stage: func(ctx context.Context, t *testing.T, first *Catalog, backend *credentialMemoryBackend) {
				t.Helper()
				version, err := first.Version(ctx, "campus")
				if err != nil {
					t.Fatal(err)
				}
				backend.deleteErr = credentialstore.CodeLocked
				defer func() { backend.deleteErr = nil }()
				if err := first.Delete(ctx, "campus", version); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := t.Context()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			firstPath := filepath.Join(dir, "configurations.json")
			lastPath := filepath.Join(dir, "configurations-v5.json")
			protected, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			store := &failingCleanupStore{SensitiveStore: protected, path: lastPath}
			backend := &credentialMemoryBackend{items: make(map[credentialstore.Reference][]byte)}
			open := func(path string) *Catalog {
				t.Helper()
				catalog, err := OpenCatalogWithCredentials(ctx, store, path, backend)
				if err != nil {
					t.Fatal(err)
				}
				return catalog
			}
			first := open(firstPath)
			const sharedPassword = "synthetic-shared"
			if _, err := first.Create(ctx, credentialConfig(), sharedPassword, false); err != nil {
				t.Fatal(err)
			}
			shared := backend.lastWritten
			original, err := os.ReadFile(firstPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(lastPath, original, 0600); err != nil {
				t.Fatal(err)
			}
			last := open(lastPath)
			if _, err := first.Create(ctx, catalogTestConfiguration("unique", "Unique"), "synthetic-unique", false); err != nil {
				t.Fatal(err)
			}
			unique := backend.lastWritten
			if scenario.stage != nil {
				scenario.stage(ctx, t, first, backend)
			}

			commitFailure := errors.New("second catalog could not be replaced")
			store.err = commitFailure
			backend.onDelete = func(credentialstore.Reference) {
				t.Fatal("wallet cleanup began before all catalog commits succeeded")
			}
			if err := ClearConfigurations(ctx, first, last); !errors.Is(err, commitFailure) {
				t.Fatalf("cleanup = %v, want second catalog commit failure", err)
			}
			if after, err := os.ReadFile(lastPath); err != nil || !bytes.Equal(original, after) {
				t.Fatalf("failed commit did not preserve the second catalog: %v", err)
			}

			// A daemon can run normal queue recovery on just the first file.
			// Let it drain an unrelated entry to exercise wallet deletion.
			first = open(firstPath)
			recovered := 0
			backend.onDelete = func(ref credentialstore.Reference) {
				if ref != unique {
					t.Fatal("first catalog tried to delete the shared credential")
				}
				recovered++
			}
			if err := first.RecoverCredentials(ctx); err != nil || recovered != 1 {
				t.Fatalf("first catalog recovery = %v, deletes = %d", err, recovered)
			}
			last = open(lastPath)
			_, credential, err := last.Resolve(ctx, "campus")
			if err != nil || credential.Password != sharedPassword {
				t.Fatalf("second catalog lost its credential: %v", err)
			}

			store.err = nil
			deleted := 0
			backend.onDelete = func(ref credentialstore.Reference) {
				if ref != shared {
					t.Fatal("explicit retry tried to delete a settled reference")
				}
				deleted++
			}
			if err := ClearConfigurations(ctx, first, last); err != nil {
				t.Fatal(err)
			}
			if err := ClearConfigurations(ctx, open(firstPath), open(lastPath)); err != nil {
				t.Fatal(err)
			}
			if deleted != 1 || len(backend.items) != 0 {
				t.Fatalf("shared credential was not cleaned exactly once, deletes = %d", deleted)
			}
			for _, path := range []string{firstPath, lastPath} {
				reopened := open(path)
				if len(reopened.records) != 0 || len(reopened.credentialCleanup) != 0 {
					t.Fatal("explicit retry did not drain both catalogs")
				}
			}
		})
	}
}

func TestKeyringOnlyCatalogRejectsPlaintextOnOpen(t *testing.T) {
	desktop, store, backend, path := newCredentialCatalogTest(t)
	if _, err := desktop.CreateWithStorage(t.Context(), credentialConfig(), "synthetic-secret", CreateOptions{StorageMode: StoragePlaintext}); err != nil {
		t.Fatal(err)
	}
	checkRejected := func() {
		t.Helper()
		writes := store.replaceCalls
		if _, err := OpenKeyringOnlyCatalog(t.Context(), store, path, backend); !credentialTestDocumentFailure(err, document.FailurePermissionDenied) || writes != store.replaceCalls {
			t.Fatalf("opening plaintext catalog: %v, writes=%d", err, store.replaceCalls-writes)
		}
	}
	checkRejected()
	if _, err := desktop.CreateWithStorage(t.Context(), catalogTestConfiguration("another", "Another"), "wallet-secret", CreateOptions{StorageMode: StorageKeyring}); err != nil {
		t.Fatal(err)
	}
	checkRejected()
}

func TestKeyringOnlyCatalogNeverFallsBack(t *testing.T) {
	_, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	catalog, err := OpenKeyringOnlyCatalog(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	backend.putErr = credentialstore.CodeNoProvider
	for _, mode := range []StorageMode{"", StorageKeyring, StoragePlaintext} {
		var want error = credentialstore.CodeUnavailable
		if mode == StoragePlaintext {
			want = credentialstore.CodeUnsupported
		}
		if _, err := catalog.CreateWithStorage(ctx, credentialConfig(), "synthetic-secret", CreateOptions{StorageMode: mode, AllowInsecureStorage: true}); !errors.Is(err, want) {
			t.Fatalf("create mode %q: %v", mode, err)
		}
		if bytes.Contains(store.data, []byte("synthetic-secret")) || store.allowedRelaxed {
			t.Fatal("failed create relaxed storage")
		}
	}
	backend.putErr = nil
	if _, err := catalog.Create(ctx, credentialConfig(), "old-secret", true); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.SetPasswordWithStorage(ctx, "campus", "replacement", true, StoragePlaintext); !errors.Is(err, credentialstore.CodeUnsupported) {
		t.Fatal(err)
	}
	before := bytes.Clone(store.data)
	backend.putErr = credentialstore.CodeNoProvider
	if _, err := catalog.SetPassword(ctx, "campus", "replacement", true); !errors.Is(err, credentialstore.CodeUnavailable) {
		t.Fatalf("password update without provider: %v", err)
	}
	if !bytes.Equal(before, store.data) || store.allowedRelaxed {
		t.Fatal("failed password update changed the committed catalog or relaxed storage")
	}
	backend.putErr = nil
	reopened, err := OpenKeyringOnlyCatalog(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredPassword(t, reopened, StorageKeyring, "old-secret")
}
