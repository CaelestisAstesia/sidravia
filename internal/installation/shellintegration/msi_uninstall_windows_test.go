//go:build windows

package shellintegration

import (
	"errors"
	"testing"
)

func TestMSIUninstallPathRollbackRequiresExactOwnedChange(t *testing.T) {
	const directory = `C:\Programs\Sidravia`
	original := pathValue{text: `%SystemRoot%;` + directory + ";;", kind: pathExpandable, exists: true}
	store := &memoryPath{value: original, owned: pathAppended}
	snapshot, err := captureUninstallPath(store, directory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := changeUninstallPath(store, directory, snapshot, false); err != nil {
		t.Fatal(err)
	}
	removed := store.value
	if removed.text != `%SystemRoot%;;` || store.owned != pathUnowned {
		t.Fatalf("incorrect ownership after uninstall: %+v %v", removed, store.owned)
	}
	if _, err := changeUninstallPath(store, directory, snapshot, true); err != nil {
		t.Fatal(err)
	}
	if store.value != original || store.owned != pathAppended {
		t.Fatalf("incorrect rollback: %+v %v", store.value, store.owned)
	}
	if _, err := changeUninstallPath(store, directory, snapshot, true); err != nil || store.writes != 2 {
		t.Fatalf("repeated rollback changed PATH: %v, %d writes", err, store.writes)
	}

	store.value = removed
	store.value.text += `C:\ConcurrentEdit`
	store.owned = pathUnowned
	if _, err := changeUninstallPath(store, directory, snapshot, true); !errors.Is(err, errPathChanged) || store.writes != 2 {
		t.Fatalf("rollback replaced an unrelated edit: %v, %d writes", err, store.writes)
	}
	if unowned, err := captureUninstallPath(store, directory); err != nil || unowned != nil {
		t.Fatalf("unowned edit was captured: %+v, %v", unowned, err)
	}
}
