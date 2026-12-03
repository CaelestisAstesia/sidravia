package configstore

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	connectionconfig "sidravia/internal/connection/config"
)

func TestOrdinaryAutomationPersistsWithTheCredentialCatalog(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	first := catalogTestConfiguration("a", "First")
	first.AutoReconnect = true
	second := catalogTestConfiguration("b", "Second")
	second.AutoLogin = true
	second.AutoReconnect = false
	if _, err := catalog.Create(ctx, first, "synthetic-a", false); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(ctx, second, "synthetic-b", false); err != nil {
		t.Fatal(err)
	}
	if got := catalog.OrdinaryAutomation(); got != (OrdinaryAutomation{SelectedConfigurationID: "b", AutoLogin: true}) {
		t.Fatalf("migrated automation = %+v", got)
	}
	version, err := catalog.Version(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	target := connectionconfig.ID("a")
	off := false
	update := OrdinaryAutomationUpdate{SelectedConfigurationID: &target, ExpectedVersion: version, AutoLogin: &off}
	before := bytes.Clone(store.data)
	store.failAt, store.failAfter = errors.New("write failed"), store.replaceCalls
	if _, err := catalog.UpdateOrdinaryAutomation(ctx, update, false); err == nil {
		t.Fatal("failed save was accepted")
	}
	if catalog.HasOrdinaryAutomation() || catalog.OrdinaryAutomation().SelectedConfigurationID != "b" || !bytes.Equal(before, store.data) {
		t.Fatal("failed save changed the policy or store")
	}
	store.failAt = nil
	applied, err := catalog.UpdateOrdinaryAutomation(ctx, update, false)
	if err != nil || applied != (OrdinaryAutomation{SelectedConfigurationID: "a"}) {
		t.Fatalf("save = %+v, %v", applied, err)
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.OrdinaryAutomation() != applied {
		t.Fatal("policy lost on catalog reopen")
	}
	value, credential, err := reopened.Resolve(ctx, "b")
	if err != nil || !value.AutoLogin || value.AutoReconnect || credential.Password != "synthetic-b" || backend.putCalls != 2 {
		t.Fatal("policy save altered the existing credential or per-configuration fields")
	}
	newVersion, err := reopened.Version(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.UpdateOrdinaryAutomation(ctx, update, false); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale selection error = %v", err)
	}
	if err := reopened.Delete(ctx, target, newVersion); err != nil {
		t.Fatal(err)
	}
	reopened, err = OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil || reopened.OrdinaryAutomation() != (OrdinaryAutomation{}) {
		t.Fatalf("reopen after delete = %v", err)
	}
}

func TestDeletingInitiallySelectedConfigurationClearsOrdinaryTarget(t *testing.T) {
	ctx := t.Context()
	store := &catalogMemoryStore{}
	path := filepath.Join(t.TempDir(), "configurations.json")
	catalog, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []connectionconfig.ID{"a", "b"} {
		if _, err := catalog.Create(ctx, catalogTestConfiguration(id, string(id)), "synthetic", false); err != nil {
			t.Fatal(err)
		}
	}
	version, err := catalog.Version(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Delete(ctx, "a", version, RemoveOptions{KeepOrdinarySelection: true}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.OrdinaryAutomation().SelectedConfigurationID; got != "" {
		t.Fatalf("deleted configuration was replaced by unselected %q", got)
	}
}

func TestCatalogWritesPreserveAnOrdinaryChoiceWithoutChangingLegacyCLIFlags(t *testing.T) {
	ctx := t.Context()
	store := &catalogMemoryStore{}
	path := filepath.Join(t.TempDir(), "configurations.json")
	catalog, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(ctx, catalogTestConfiguration("b", "First"), "synthetic", false); err != nil {
		t.Fatal(err)
	}
	// Deliberately insert a new ID that sorts before the initial selection.
	if _, err := catalog.CreateWithStorage(ctx, catalogTestConfiguration("a", "Second"), "synthetic", CreateOptions{KeepOrdinarySelection: true}); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := catalog.Update(ctx, "a", Update{Patch: connectionconfig.Patch{AutoLogin: &on}}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.OrdinaryAutomation(); got.SelectedConfigurationID != "b" || got.AutoLogin {
		t.Fatalf("new configuration or legacy CLI flag changed explicit ordinary policy: %+v", got)
	}
	if config, err := reopened.Get(ctx, "a"); err != nil || !config.AutoLogin {
		t.Fatalf("legacy CLI flag was not saved: %v", err)
	}
}

func TestLegacyCreateCannotFillAnExplicitEmptyOrdinarySelection(t *testing.T) {
	ctx := t.Context()
	store := &catalogMemoryStore{}
	catalog, err := OpenCatalog(ctx, store, filepath.Join(t.TempDir(), "configurations.json"))
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := catalog.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoLogin: &on}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(ctx, catalogTestConfiguration("advanced", "Advanced"), "synthetic", false); err != nil {
		t.Fatal(err)
	}
	if id, _ := catalog.AutomaticLoginTarget(); id != "" {
		t.Fatalf("legacy creation enabled ordinary automatic login for %q", id)
	}
}
