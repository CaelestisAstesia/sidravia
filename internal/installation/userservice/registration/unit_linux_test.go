//go:build linux

package registration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	productlayout "sidravia/internal/installation/layout"
)

func TestRenderUserUnitUsesResolvedPackagePaths(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "data %n")
	cache := filepath.Join(root, "cache")
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_CACHE_HOME", cache)

	installed := filepath.Join(root, "installed")
	t.Setenv("SIDRAVIA_DEVELOPMENT", "1")
	layout, err := productlayout.ResolveTarget(installed, productlayout.Namespace{})
	if err != nil {
		t.Fatal(err)
	}
	unit, err := renderUserUnit(layout)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"ExecStart=\":" + installed + "/sidraviad\"\n",
		"Environment=\"XDG_CONFIG_HOME=" + strings.ReplaceAll(config, "%", "%%") + "\"\n",
		"Environment=\"XDG_CACHE_HOME=" + cache + "\"\n",
	} {
		if !strings.Contains(string(unit), line) {
			t.Errorf("installed unit lacks %q", line)
		}
	}

	portable := filepath.Join(root, "portable folder")
	if err := os.Mkdir(portable, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(portable, productlayout.DescriptionName), []byte(productlayout.PortableCoreDescription), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err = productlayout.ResolveTarget(portable, productlayout.Namespace{})
	if err != nil {
		t.Fatal(err)
	}
	unit, err = renderUserUnit(layout)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "ExecStart=\":"+portable+"/sidraviad\"\n") ||
		strings.Contains(string(unit), "XDG_CONFIG_HOME=") {
		t.Errorf("portable unit should keep data beside the executable")
	}
}

func TestUnitPathCannotInjectDirectives(t *testing.T) {
	if _, err := quoteUnitPath("/tmp/rejected\nExecStart=/other"); err == nil {
		t.Fatal("accepted a path containing a newline")
	}
}

func TestReadCanonicalLogLevels(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SIDRAVIA_DEVELOPMENT", "1")
	layout, err := productlayout.ResolveTarget(root, productlayout.Namespace{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := Encode(layout)
	if err != nil || UnitLogLevel(layout, data) != "debug" {
		t.Fatalf("new registration does not default to Debug: %v", err)
	}
	path := filepath.Join(root, UnitName)
	for _, level := range []string{"info", "debug", "trace"} {
		t.Run(level, func(t *testing.T) {
			data, err := EncodeWithLogLevel(layout, level)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			actual, canonical, err := Read(path)
			if err != nil || actual != layout || UnitLogLevel(actual, canonical) != level {
				t.Fatalf("Read canonical %s registration: %v", level, err)
			}
			tampered := strings.Replace(string(data), "Type=exec", "Type=simple", 1)
			if err := os.WriteFile(path, []byte(tampered), 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Read(path); err != ErrConflict {
				t.Fatalf("tampered registration: %v", err)
			}
		})
	}
}
