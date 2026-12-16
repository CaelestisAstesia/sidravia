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
		release, err := PinPrivateFileDirectory(file)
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
	if release, err := PinPrivateFileDirectory(filepath.Join(missing, "private", "catalog.json")); err == nil {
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
	if release, err := PinPrivateFileDirectory(filepath.Join(leaf, "catalog.json")); err == nil {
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
	if release, err := PinPrivateFileDirectory(filepath.Join(link, "private", "catalog.json")); err == nil {
		t.Fatal("followed redirected ancestor", release())
	}
	if _, err := os.Stat(filepath.Join(target, "private")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote through redirect", err)
	}
}

func TestPrivateDirectoryRejectsExistingUnsafeFile(t *testing.T) {
	owner, err := currentTokenOwnerSID()
	if err != nil {
		t.Fatal(err)
	}
	if owner == localSystemSID {
		t.Skip("requires a non-System profile")
	}
	root := t.TempDir()
	file := filepath.Join(root, "private", "catalog.json")
	release, err := PinPrivateFileDirectory(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		release, err := PinPrivateFileDirectory(file)
		if err == nil {
			t.Fatal("accepted unsafe file", release())
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	snapshot, err := inspectWindowsSecurity(file)
	if err != nil || snapshot.daclProtected {
		t.Fatal("changed inherited file ACL", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}

	store, err := NewSecureStore(SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceSensitive(t.Context(), file, []byte("{}"), 64, false); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias.json")
	if err := os.Link(file, alias); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	release, err = PinPrivateFileDirectory(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateDirectoryDescriptorPolicy(t *testing.T) {
	owner := resolvedOwner{sid: "S-1-5-21-1-2-3-1001"}
	identity := "O:" + owner.sid + "G:" + owner.sid
	user := "(A;OICI;FA;;;" + owner.sid + ")"
	system := "(A;OICI;FA;;;SY)"
	for _, tc := range []struct {
		name, sddl string
		allow      bool
	}{
		{"issued", directorySDDL(owner), true},
		{"canonicalized", identity + "D:PAI" + system + user, true},
		{"unprotected", identity + "D:AI" + system + user, false},
		{"extra", identity + "D:P" + system + user + "(D;;FW;;;WD)", false},
		{"duplicate", identity + "D:P" + system + system, false},
		{"principal", identity + "D:P" + user + "(A;OICI;FA;;;BA)", false},
		{"mask", identity + "D:P" + user + "(A;OICI;FR;;;SY)", false},
		{"flags", identity + "D:P" + user + "(A;OI;FA;;;SY)", false},
		{"owner", "O:SYG:" + owner.sid + "D:P" + system + user, false},
		{"group", "O:" + owner.sid + "G:SYD:P" + system + user, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyPrivateDescriptor(sd, owner, objectInheritAce|containerInheritAce); (err == nil) != tc.allow {
				t.Fatalf("allow=%t: %v", tc.allow, err)
			}
		})
	}
}
