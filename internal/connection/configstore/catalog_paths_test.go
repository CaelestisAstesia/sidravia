package configstore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
)

func TestActiveCatalogFallback(t *testing.T) {
	for _, tc := range []string{"v5", "v7", "alpha collision", "future", "corrupt", "absent", "source changed", "target appeared"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			active, previous := filepath.Join(dir, layout.ConfigurationsFileName), filepath.Join(dir, layout.PreviousConfigurationsFileName)
			store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, _, backend, _ := newCredentialCatalogTest(t)
			old, err := OpenCatalogWithCredentials(ctx, store, previous, backend)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = old.Create(ctx, catalogTestConfiguration("a", "First"), "synthetic", false); err != nil {
				t.Fatal(err)
			}
			on, off := true, false
			if tc != "v5" {
				if _, err = old.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoLogin: &on}, false); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := os.ReadFile(previous)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "absent" {
				if err = os.Remove(previous); err != nil {
					t.Fatal(err)
				}
			}
			collision := map[string][]byte{"alpha collision": legacyCatalogFixture(), "future": []byte(`{"schemaVersion":999,"configurations":[]}`), "corrupt": []byte("bad")}[tc]
			if collision != nil {
				if err = os.WriteFile(active, collision, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "alpha collision" {
				if _, err := OpenActiveCatalog(ctx, store, active, previous, backend, true); err == nil {
					t.Fatal("service accepted desktop alpha")
				}
			}
			c, err := OpenActiveCatalog(ctx, store, active, previous, backend, false)
			if tc == "future" || tc == "corrupt" {
				if err == nil {
					t.Fatal("unexpected fallback")
				}
				got, _ := os.ReadFile(active)
				if !bytes.Equal(got, collision) {
					t.Fatal("unexpected overwrite")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc == "source changed" || tc == "target appeared" {
				file := previous
				if tc == "target appeared" {
					file = active
				}
				changed := append(saved, ' ')
				if err := os.WriteFile(file, changed, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := c.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoLogin: &off}, false); err == nil {
					t.Fatal("concurrent edit ignored")
				}
				if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, changed) {
					t.Fatal("changed file overwritten")
				}
				return
			}
			if tc == "absent" {
				if len(c.records) != 0 {
					t.Fatal("expected empty catalog")
				}
				return
			}
			if c.OrdinaryAutomation() != old.OrdinaryAutomation() || c.records["a"].reference != old.records["a"].reference {
				t.Fatal("lost state")
			}
			if _, err = c.UpdateOrdinaryAutomation(ctx, OrdinaryAutomationUpdate{AutoReconnect: &on, AutoLogin: &off}, false); err != nil {
				t.Fatal(err)
			}
			if tc == "alpha collision" {
				matches, _ := filepath.Glob(filepath.Join(dir, ".configurations.backup-*.json"))
				if len(matches) != 1 {
					t.Fatal(matches)
				}
				backup, _ := os.ReadFile(matches[0])
				if !bytes.Equal(backup, collision) {
					t.Fatal("lost historical catalog")
				}
			}
			before, err := os.ReadFile(previous)
			if err != nil || !bytes.Equal(before, saved) {
				t.Fatal("fallback modified")
			}
			reopened, err := OpenActiveCatalog(ctx, store, active, previous, backend, false)
			if err != nil || reopened.OrdinaryAutomation().AutoLogin || !reopened.OrdinaryAutomation().AutoReconnect {
				t.Fatal("did not prefer active catalog", err)
			}
		})
	}
}
