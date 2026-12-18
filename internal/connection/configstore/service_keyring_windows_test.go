package configstore

import (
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

// The SCM fixture verifies the service identity and resolves its layout before
// calling this test-only entry. The callback must finish all work before exit.
func withServiceKeyring(ctx context.Context, paths layout.Layout, path string, use func(*Catalog) error) (result error) {
	live := paths.ConfigurationsPath
	if !filepath.IsAbs(live) || filepath.Dir(path) != filepath.Dir(live) || strings.EqualFold(filepath.Clean(path), live) {
		return errors.New("expected a separate fixture in the service directory")
	}
	release, err := securefile.PinPrivateFileDirectory(path)
	if err != nil {
		return errors.New("pin service catalog directory")
	}
	defer func() { result = errors.Join(result, release()) }()

	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return errors.New("prepare protected store")
	}
	catalog, err := OpenKeyringOnlyCatalog(ctx, store, path, credentialstore.New(paths))
	if err != nil {
		return errors.New("open protected catalog")
	}
	return use(catalog)
}

func exerciseServiceKeyring(ctx context.Context, paths layout.Layout, path string, phase string) error {
	if phase == "create" {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("expected a new catalog")
		}
	}
	return withServiceKeyring(ctx, paths, path, func(catalog *Catalog) error {
		return exerciseKeyringPhase(ctx, catalog, phase)
	})
}

func TestServiceKeyringScope(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "private")
	paths := layout.Layout{ConfigurationsPath: filepath.Join(dir, layout.ConfigurationsFileName)}
	for _, path := range []string{paths.ConfigurationsPath, filepath.Join(root, "outside.json")} {
		if err := withServiceKeyring(t.Context(), paths, path, func(*Catalog) error {
			t.Fatal("unexpected access to a non-fixture catalog")
			return nil
		}); err == nil {
			t.Fatal("expected fixture path rejection")
		}
	}
	// Open an empty catalog, never write to the developer's credential store.
	failure := errors.New("stop after open")
	for _, want := range []error{nil, failure} {
		err := withServiceKeyring(t.Context(), paths, filepath.Join(dir, "fixture.json"), func(catalog *Catalog) error {
			if !catalog.keyringOnly || catalog.StorageProtection() != securefile.ProtectionProtected {
				t.Fatal("service catalog permitted insecure storage")
			}
			if err := os.Rename(dir, dir+"-moved"); err == nil {
				t.Fatal("service directory could be replaced during use")
			}
			return want
		})
		if !errors.Is(err, want) {
			t.Fatalf("service catalog scope: %v", err)
		}
		if err := os.Remove(dir); err != nil {
			t.Fatalf("directory still pinned after callback: %v", err)
		}
	}
}
