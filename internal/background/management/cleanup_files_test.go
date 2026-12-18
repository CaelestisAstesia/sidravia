//go:build linux

package management

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	productlayout "sidravia/internal/installation/layout"
)

func TestCleanupScopeAndStalePreview(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	layout := productlayout.Layout{
		ExecutableDirectory: filepath.Join(root, "installed"),
		ConfigurationsPath:  filepath.Join(root, "settings", "configurations.json"),
		RuntimeInfoPath:     filepath.Join(root, "cache", "runtime.json"),
		DaemonLogPath:       filepath.Join(root, "cache", "logs", "sidraviad.log"),
	}
	settings := filepath.Join(filepath.Dir(layout.ConfigurationsPath), "gui-settings.json")
	unknown := filepath.Join(filepath.Dir(layout.DaemonLogPath), "my-export.txt")
	for _, path := range []string{settings, unknown, layout.DaemonLogPath, layout.RuntimeInfoPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := inspectCleanup(layout)
	if err != nil || !slices.Equal(before.categories(), []string{"gui_settings", "runtime", "logs"}) {
		t.Fatalf("inspectCleanup: %v %v", before.categories(), err)
	}
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(settings, changed, changed); err != nil {
		t.Fatal(err)
	}
	if result := applyCleanup(t.Context(), layout, &before); result.Code != "cleanup_preview_expired" {
		t.Fatalf("stale apply result: %+v", result)
	}
	if err := os.Symlink(unknown, filepath.Join(filepath.Dir(layout.DaemonLogPath), "manager.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectCleanup(layout); err == nil {
		t.Fatal("cleanup accepted a linked log")
	}
	if err := os.Remove(filepath.Join(filepath.Dir(layout.DaemonLogPath), "manager.log")); err != nil {
		t.Fatal(err)
	}
	result := applyCleanup(t.Context(), layout, nil)
	if !result.OK || result.Code != "cleanup_completed" {
		t.Fatalf("apply result: %+v", result)
	}
	for _, path := range []string{settings, layout.RuntimeInfoPath, layout.DaemonLogPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("product file survives cleanup: %v", err)
		}
	}
	if data, err := os.ReadFile(unknown); err != nil || string(data) != "synthetic" {
		t.Fatalf("external export changed: %v", err)
	}
	lockPath := settings + ".lock"
	previous, err := os.ReadFile(lockPath)
	if err != nil || len(previous) != 32 {
		t.Fatalf("cleanup generation missing: %v", err)
	}
	if repeated := applyCleanup(t.Context(), layout, nil); !repeated.OK || repeated.Code != "cleanup_no_data" {
		t.Fatalf("empty cleanup result: %+v", repeated)
	}
	current, err := os.ReadFile(lockPath)
	if err != nil || len(current) != 32 || string(previous) == string(current) {
		t.Fatalf("empty cleanup did not advance generation: %v", err)
	}
}

func TestCleanupRejectsNewCategoriesAfterPreview(t *testing.T) {
	for _, category := range []string{"logs", "update_cache"} {
		t.Run(category, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			layout := productlayout.Layout{
				ExecutableDirectory: filepath.Join(root, "installed"),
				ConfigurationsPath:  filepath.Join(root, "settings", "configurations.json"),
				RuntimeInfoPath:     filepath.Join(root, "cache", "runtime.json"),
				DaemonLogPath:       filepath.Join(root, "cache", "logs", "sidraviad.log"),
			}
			settings := filepath.Join(filepath.Dir(layout.ConfigurationsPath), "gui-settings.json")
			for _, path := range []string{settings, layout.RuntimeInfoPath} {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			preview, err := inspectCleanup(layout)
			if err != nil || !slices.Equal(preview.categories(), []string{"gui_settings", "runtime"}) {
				t.Fatalf("unexpected preview categories: %v, %v", preview.categories(), err)
			}
			token := preview.confirmation(true)
			if err := os.Remove(layout.RuntimeInfoPath); err != nil {
				t.Fatal(err)
			}
			stopped, err := inspectCleanup(layout)
			if err != nil || !stopped.matchesConfirmation(token) || !preview.allows(stopped) {
				t.Fatalf("normal runtime removal invalidated the preview: %v", err)
			}

			added := layout.DaemonLogPath
			if category == "update_cache" {
				// An installed stable core RPM cache is discovered by its package identity.
				identity := sha256.Sum256([]byte(layout.ExecutableDirectory + "\x00core-rpm\x00stable"))
				added = filepath.Join(filepath.Dir(layout.RuntimeInfoPath), "updates", hex.EncodeToString(identity[:16]))
				if err := os.MkdirAll(added, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(added), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(added, []byte("synthetic log"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			expanded, err := inspectCleanup(layout)
			if err != nil || !slices.Contains(expanded.categories(), category) {
				t.Fatalf("new category missing: %v, %v", expanded.categories(), err)
			}
			if expanded.matchesConfirmation(token) {
				t.Fatal("old token accepted the new category")
			}
			if result := applyCleanup(t.Context(), layout, &preview); result.OK || result.Code != "cleanup_preview_expired" {
				t.Fatalf("apply accepted new category: %+v", result)
			}
			for _, path := range []string{added, settings} {
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("rejected apply changed existing data: %v", err)
				}
			}
			if err := os.Remove(added); err != nil {
				t.Fatal(err)
			}
			if result := applyCleanup(t.Context(), layout, &preview); !result.OK || result.Code != "cleanup_completed" {
				t.Fatalf("apply after normal runtime removal: %+v", result)
			}
		})
	}
}

func TestCleanupRecognizesOnlySupportedLegacyCatalogsAtOldName(t *testing.T) {
	for _, tc := range []struct {
		name, file, document string
		want                 string
	}{
		{"alpha backup", productlayout.AlphaBackupName, `{"schemaVersion":4,"configurations":[]}`, "cleanup_completed"},
		{"unrecognized backup", productlayout.AlphaBackupName, `{"schemaVersion":99,"configurations":[]}`, "cleanup_catalog_unavailable"},
		{"valid legacy", legacyCleanupCatalog, `{"schemaVersion":4,"configurations":[]}`, "cleanup_completed"},
		{"invalid legacy", legacyCleanupCatalog, `{"schemaVersion":4,"configurations":null}`, "cleanup_catalog_unavailable"},
		{"old schema at v5 name", productlayout.PreviousConfigurationsFileName, `{"schemaVersion":4,"configurations":[]}`, "cleanup_catalog_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			layout := productlayout.Layout{
				ExecutableDirectory: filepath.Join(root, "installed"),
				ConfigurationsPath:  filepath.Join(root, productlayout.ConfigurationsFileName),
				RuntimeInfoPath:     filepath.Join(root, "cache", "runtime.json"),
				DaemonLogPath:       filepath.Join(root, "cache", "logs", "sidraviad.log"),
			}
			path := filepath.Join(root, tc.file)
			if err := os.WriteFile(path, []byte(tc.document), 0600); err != nil {
				t.Fatal(err)
			}
			preview, err := inspectCleanup(layout)
			if err != nil {
				t.Fatal(err)
			}
			if result := applyCleanup(t.Context(), layout, &preview); result.Code != tc.want {
				t.Fatalf("cleanup result: %+v, want %s", result, tc.want)
			}
			if _, err := os.Stat(path); os.IsNotExist(err) != (tc.want == "cleanup_completed") {
				t.Fatalf("unexpected catalog state: %v", err)
			}
		})
	}
}

func TestCleanupRejectsRedirectedCandidateRoot(t *testing.T) {
	root := t.TempDir()
	l := productlayout.Layout{ConfigurationsPath: filepath.Join(root, "configurations.json"), RuntimeInfoPath: filepath.Join(root, "runtime.json"), DaemonLogPath: filepath.Join(root, "logs", "daemon.log")}
	if err := os.Mkdir(filepath.Join(root, "updates"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "updates", "candidates")); err != nil {
		t.Skip(err)
	}
	if _, err := inspectCleanup(l); err == nil {
		t.Fatal("accepted redirected cache")
	}
}
