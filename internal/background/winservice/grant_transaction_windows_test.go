package winservice

import (
	"crypto/rand"
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Only the isolated machine installation job writes this random sibling.
// Never touch the installed Service key or delete pre-existing objects.
func TestGrantTransactionInterruption(t *testing.T) {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Getenv("SIDRAVIA_TEST_MACHINE_MSI_DIR") == "" {
		t.Skip("requires a disposable hosted machine MSI runner")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("expected an elevated test process")
	}
	base := `SOFTWARE\Sidravia\GrantTest-` + rand.Text()
	child := base + `\Runtime`
	const acl = "O:BAD:P(A;;KA;;;BA)(A;;KA;;;SY)"
	interrupted := errors.New("interrupt before commit")
	create := func(tx grantTransaction) (result error) {
		parent, err := tx.create(base, acl)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, parent.Close()) }()
		rt, err := tx.create(child, acl)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rt.Close()) }()
		if err := errors.Join(checkGrantKey(parent, nil), checkGrantKey(rt, nil)); err != nil {
			return err
		}
		return parent.SetStringValue(previousACL, acl)
	}
	assertMissing := func() {
		t.Helper()
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.READ|registry.WOW64_64KEY)
		if err == nil {
			key.Close()
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			t.Fatalf("unexpected registration after rollback/removal: %v", err)
		}
	}
	if err := transactGrant(func(tx grantTransaction) error {
		if err := create(tx); err != nil {
			return err
		}
		return interrupted
	}); !errors.Is(err, interrupted) {
		t.Fatalf("stage grant: %v", err)
	}
	assertMissing()
	if err := transactGrant(create); err != nil {
		t.Fatal(err)
	}
	// Verify ownership before cleanup, including on the error path.
	remove := func(tx grantTransaction) (result error) {
		parent, err := tx.open(base, nil)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, parent.Close()) }()
		value, typ, err := parent.GetStringValue(previousACL)
		if err != nil || typ != registry.SZ || value != acl {
			return errors.Join(ErrAccessDenied, err)
		}
		stats, err := parent.Stat()
		if err != nil || stats.ValueCount != 1 || stats.SubKeyCount != 1 {
			return errors.Join(ErrAccessDenied, err)
		}
		rt, err := tx.open(child, nil)
		if err != nil {
			return err
		}
		info, err := rt.Stat()
		if err = errors.Join(err, rt.Close()); err != nil {
			return err
		}
		if info.ValueCount != 0 || info.SubKeyCount != 0 {
			return ErrAccessDenied
		}
		if err := tx.remove(child); err != nil {
			return err
		}
		return tx.remove(base)
	}
	t.Cleanup(func() {
		if err := transactGrant(remove); err != nil {
			t.Errorf("remove owned trial keys: %v", err)
			return
		}
		assertMissing()
	})
	if err := transactGrant(create); !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		t.Fatalf("unexpected duplicate grant result: %v", err)
	}
	if err := transactGrant(func(tx grantTransaction) error {
		if err := remove(tx); err != nil {
			return err
		}
		return interrupted
	}); !errors.Is(err, interrupted) {
		t.Fatalf("stage revocation: %v", err)
	}
}
