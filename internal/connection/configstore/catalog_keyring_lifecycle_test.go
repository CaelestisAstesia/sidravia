package configstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
)

// The isolated SCM fixture verifies the service identity and supplies a unique
// private path shared by two service starts. Never use the live catalog.
func exerciseServiceKeyring(ctx context.Context, paths layout.Layout, path string, phase string) error {
	if paths.ConfigurationsPath == "" || strings.EqualFold(filepath.Clean(path), filepath.Clean(paths.ConfigurationsPath)) {
		return errors.New("expected a separate service fixture")
	}
	return exerciseKeyringPhase(ctx, path, phase, credentialstore.New(paths))
}

func exerciseKeyringPhase(ctx context.Context, path, phase string, backend credentialstore.Backend) error {
	const original, replacement = "synthetic-service-first", "synthetic-service-second"
	switch phase {
	case "create":
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("expected a new catalog")
		}
	case "reopen":
	default:
		return errors.New("unknown keyring phase")
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return errors.New("prepare protected store")
	}
	open := func() (*Catalog, error) {
		return OpenKeyringOnlyCatalog(ctx, store, path, backend)
	}
	catalog, err := open()
	if err != nil {
		return errors.New("open protected catalog")
	}
	cfg := credentialConfig()
	id := cfg.ConfigurationID
	if phase == "create" {
		if _, err := catalog.Create(ctx, cfg, original, false); err != nil {
			return errors.New("create keyring record")
		}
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
		if err := exerciseKeyringPhase(t.Context(), path, phase, backend); err != nil {
			t.Fatalf("%s: %v", phase, err)
		}
	}
	if len(backend.items) != 0 || backend.putCalls != 2 {
		t.Fatal("unexpected credential lifecycle")
	}
}
