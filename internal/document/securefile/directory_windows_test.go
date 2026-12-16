package securefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateDirectoryPinsProfileUntilStoreCloses(t *testing.T) {
	owner, err := currentTokenOwnerSID()
	if err != nil {
		t.Fatal(err)
	}
	if owner == localSystemSID {
		t.Skip("requires a non-System profile")
	}
	root := t.TempDir()
	parent := filepath.Join(root, "profile")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "private")
	file := filepath.Join(dir, "catalog.json")
	store, err := NewSecureStore(SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Exercise both the first creation and the ACL left by a previous write.
	for i := 0; i < 2; i++ {
		release, err := LockPrivateDirectory(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := release(); err != nil {
				t.Error(err)
			}
		})
		assertWindowsProtectedOwnerSystemOnly(t, dir, owner)
		for _, path := range []string{parent, dir} {
			if err := os.Rename(path, path+"-moved"); err == nil {
				t.Fatalf("renamed pinned path %s", path)
			}
		}
		if err := store.ReplaceSensitive(t.Context(), file, []byte("{}"), 64, false); err != nil {
			t.Fatal(err)
		}
		assertWindowsProtectedOwnerSystemOnly(t, file, owner)
		if err := release(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(parent, parent+"-released"); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateDirectoryRejectsUntrustedLeafWithoutTakingOwnership(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing")
	if release, err := LockPrivateDirectory(filepath.Join(missing, "private")); err == nil {
		t.Fatal("unexpected creation of missing ancestors", release())
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created missing parent", err)
	}
	// A regular inherited ACL is not a private, protected directory ACL.
	leaf := filepath.Join(root, "inherited")
	if err := os.Mkdir(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	if release, err := LockPrivateDirectory(leaf); err == nil {
		t.Fatal("accepted inherited ACL", release())
	}
	snapshot, err := inspectWindowsSecurity(leaf)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.daclProtected {
		t.Fatal("changed rejected leaf ACL")
	}
	if err := os.Remove(leaf); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateDirectoryRejectsRedirectedAncestor(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "alias")
	target := t.TempDir()
	if err := os.Symlink(target, link); err != nil {
		if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skip("requires Windows symlink support")
		}
		t.Fatal(err)
	}
	if release, err := LockPrivateDirectory(filepath.Join(link, "private")); err == nil {
		t.Fatal("followed redirected ancestor", release())
	}
	if _, err := os.Stat(filepath.Join(target, "private")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote through redirect", err)
	}
}
