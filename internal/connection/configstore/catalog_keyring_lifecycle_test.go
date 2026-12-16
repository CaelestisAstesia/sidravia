package configstore

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document/securefile"
)

// The synthetic test and the two SCM invocations use the same checks. Reopen
// through the original store while the caller still owns the directory.
func exerciseKeyringPhase(ctx context.Context, catalog *Catalog, phase string) error {
	const original, replacement = "synthetic-service-first", "synthetic-service-second"
	store, path, backend := catalog.store, catalog.path, catalog.backend
	open := func() (*Catalog, error) {
		return OpenKeyringOnlyCatalog(ctx, store, path, backend)
	}
	cfg := credentialConfig()
	id := cfg.ConfigurationID
	switch phase {
	case "create":
		if _, err := catalog.Create(ctx, cfg, original, false); err != nil {
			return errors.New("create keyring record")
		}
	case "reopen":
	default:
		return errors.New("unknown keyring phase")
	}
	check := func(catalog *Catalog, want string) (credentialstore.Reference, error) {
		data, exists, err := store.Read(ctx, path, catalogFileSizeLimit)
		if err != nil || !exists || bytes.Contains(data, []byte(original)) || bytes.Contains(data, []byte(replacement)) {
			return "", errors.New("expected a persisted catalog without passwords")
		}
		if len(catalog.records) != 1 || len(catalog.credentialCleanup) != 0 {
			return "", errors.New("unexpected fixture records or pending cleanup")
		}
		ref, err := catalog.credentialReference(ctx, id, "")
		if err != nil || !ref.Valid() || !bytes.Contains(data, []byte(ref)) {
			return "", errors.New("missing persisted credential reference")
		}
		_, secret, err := catalog.Resolve(ctx, id)
		if err != nil || secret.Password != want {
			return "", errors.New("resolve synthetic credential")
		}
		return ref, nil
	}
	first, err := check(catalog, original)
	if err != nil || phase == "create" {
		return err
	}
	if _, err := catalog.SetPassword(ctx, id, replacement, false); err != nil {
		return errors.New("rotate keyring credential")
	}
	catalog, err = open()
	if err != nil {
		return errors.New("reopen rotated catalog")
	}
	second, err := check(catalog, replacement)
	if err != nil {
		return err
	}
	if _, err := backend.Read(ctx, first); first == second || !errors.Is(err, credentialstore.CodeMissing) {
		return errors.New("old credential was not retired")
	}
	version, err := catalog.Version(ctx, id)
	if err != nil || catalog.Delete(ctx, id, version) != nil {
		return errors.New("delete keyring record")
	}
	if _, err := backend.Read(ctx, second); !errors.Is(err, credentialstore.CodeMissing) {
		return errors.New("replacement credential was not retired")
	}
	catalog, err = open()
	if err != nil || len(catalog.records) != 0 || len(catalog.credentialCleanup) != 0 {
		return errors.New("expected an empty catalog after deletion")
	}
	return nil
}

func TestKeyringOnlyCatalogLifecycle(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "service-test.json")
	backend := &credentialMemoryBackend{items: make(map[credentialstore.Reference][]byte)}
	for _, phase := range []string{"create", "reopen"} {
		store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := OpenKeyringOnlyCatalog(t.Context(), store, path, backend)
		if err != nil {
			t.Fatal(err)
		}
		if err := exerciseKeyringPhase(t.Context(), catalog, phase); err != nil {
			t.Fatalf("%s: %v", phase, err)
		}
	}
	if len(backend.items) != 0 || backend.putCalls != 2 {
		t.Fatal("unexpected credential lifecycle")
	}
}
