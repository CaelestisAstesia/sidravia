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

func TestOrdinaryDeletionSelectsAdjacentConfigurationAndPersistsSwitches(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		ids                    []connectionconfig.ID
		selected, remove, want connectionconfig.ID
	}{
		{"first", []connectionconfig.ID{"d", "b", "a", "c"}, "a", "a", "b"},
		{"middle", []connectionconfig.ID{"d", "b", "a", "c"}, "b", "b", "c"},
		{"last", []connectionconfig.ID{"d", "b", "a", "c"}, "d", "d", "c"},
		{"only configuration", []connectionconfig.ID{"a"}, "a", "a", ""},
		{"unselected", []connectionconfig.ID{"d", "b", "a", "c"}, "b", "c", "b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			store := &catalogMemoryStore{}
			path := filepath.Join(t.TempDir(), "configurations.json")
			catalog, err := OpenCatalog(ctx, store, path)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range tt.ids {
				if _, err := catalog.Create(ctx, catalogTestConfiguration(id, "Same label"), "synthetic", false); err != nil {
					t.Fatal(err)
				}
			}
			on, off := true, false
			if _, err := catalog.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{
				SelectedConfigurationID: &tt.selected, ExpectedVersion: currentCatalogVersion(t, catalog, tt.selected),
				AutoLogin: &on, AutoReconnect: &off,
			}, false); err != nil {
				t.Fatal(err)
			}
			if err := catalog.Delete(ctx, tt.remove, currentCatalogVersion(t, catalog, tt.remove), RemoveOptions{KeepOrdinarySelection: true}); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenCatalog(ctx, store, path)
			if err != nil {
				t.Fatal(err)
			}
			want := OrdinaryAutomation{SelectedConfigurationID: tt.want, AutoLogin: true}
			if got := reopened.OrdinaryAutomation(); got != want {
				t.Fatalf("automation after reopening = %+v, want %+v", got, want)
			}
			if target, _ := reopened.AutomaticLoginTarget(); target != tt.want {
				t.Fatalf("startup target = %q, want %q", target, tt.want)
			}
			if found, err := reopened.HasRecord(ctx, tt.remove); found || err != nil {
				t.Fatalf("deleted configuration still present: %v, %v", found, err)
			}
		})
	}
}

func TestRemovingUnselectedLegacyLoginConflictPreservesOrdinaryPolicy(t *testing.T) {
	ctx := t.Context()
	store := &catalogMemoryStore{}
	path := filepath.Join(t.TempDir(), "configurations.json")
	catalog, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []connectionconfig.ID{"a", "b"} {
		value := catalogTestConfiguration(id, string(id))
		value.AutoReconnect = id == "a"
		if _, err := catalog.Create(ctx, value, "synthetic", false); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a legacy conflict that current write entry points reject.
	for id, record := range catalog.records {
		record.configuration.AutoLogin = true
		catalog.records[id] = record
	}
	store.data, err = encodeCatalogDocument(catalog.records, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err = OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	want := OrdinaryAutomation{SelectedConfigurationID: "a", AutoReconnect: true}
	if got := catalog.OrdinaryAutomation(); got != want {
		t.Fatalf("legacy automation = %+v, want %+v", got, want)
	}
	if err := catalog.Delete(ctx, "b", currentCatalogVersion(t, catalog, "b"), RemoveOptions{KeepOrdinarySelection: true}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenCatalog(ctx, store, path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.OrdinaryAutomation(); got != want {
		t.Fatalf("automation after removing the unselected login conflict = %+v, want %+v", got, want)
	}
}

func TestLegacyOrdinaryDeletionKeepsCredentialAndTargetOnFailedCommit(t *testing.T) {
	catalog, store, backend, path := newCredentialCatalogTest(t)
	ctx := t.Context()
	for _, id := range []connectionconfig.ID{"c", "a", "b"} {
		value := catalogTestConfiguration(id, string(id))
		value.AutoLogin = id == "b"
		value.AutoReconnect = id != "b"
		if _, err := catalog.Create(ctx, value, "synthetic-"+string(id), false); err != nil {
			t.Fatal(err)
		}
	}
	version := currentCatalogVersion(t, catalog, "b")
	before := bytes.Clone(store.data)
	store.failAt, store.failAfter = errors.New("write failed"), store.replaceCalls
	if err := catalog.Delete(ctx, "b", version, RemoveOptions{KeepOrdinarySelection: true}); !errors.Is(err, store.failAt) {
		t.Fatalf("delete error = %v", err)
	}
	if catalog.HasOrdinaryAutomation() ||
		catalog.OrdinaryAutomation() != (OrdinaryAutomation{SelectedConfigurationID: "b", AutoLogin: true}) ||
		!bytes.Equal(before, store.data) || len(backend.items) != 3 {
		t.Fatal("failed removal changed the selection, disk or credentials")
	}
	store.failAt = nil
	if err := catalog.Delete(ctx, "b", version, RemoveOptions{KeepOrdinarySelection: true}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.OrdinaryAutomation() != (OrdinaryAutomation{SelectedConfigurationID: "c", AutoLogin: true}) ||
		len(backend.items) != 2 {
		t.Fatal("retry did not advance the inherited selection and remove the credential")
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
