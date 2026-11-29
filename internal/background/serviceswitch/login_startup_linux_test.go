//go:build linux

package serviceswitch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
	"sidravia/internal/installation/userservice"
)

func TestLoginStartupMigratesAndRestoresOwnedEntry(t *testing.T) {
	layout := productlayout.Layout{ExecutableDirectory: t.TempDir()}
	for _, name := range []string{"sidraviamanager", "sidravia_gui"} {
		if err := os.WriteFile(filepath.Join(layout.ExecutableDirectory, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg, err := shellintegration.NewDesktopStartup(layout)
	if err != nil {
		t.Fatal(err)
	}
	read := func() shellintegration.DesktopStartupEntry {
		t.Helper()
		entry, err := xdg.Read()
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	if err := xdg.Set(read(), shellintegration.StartupDaemon); err != nil {
		t.Fatal(err)
	}
	state := userservice.ServiceState{
		Supported: true, RegistrationKnown: true, Registered: true, Directory: layout.ExecutableDirectory,
	}
	if intent := startupIntent(layout, state, read()); intent != shellintegration.StartupDaemon {
		t.Fatalf("lost daemon login intent after takeover: %q", intent)
	}
	var failDisable bool
	rejected := errors.New("test manager rejected disable")
	service := func(action string) (userservice.ServiceState, error) {
		switch action {
		case "enable":
			state.Enabled = true
		case "disable":
			if failDisable {
				return state, rejected
			}
			state.Enabled = false
		default:
			t.Fatalf("unexpected service action: %s", action)
		}
		return state, nil
	}
	set := func(mode string) error {
		return setLoginStartup(xdg, read(), state, mode, service)
	}
	if err := set(shellintegration.StartupDaemon); err != nil || !state.Enabled || read().Mode != shellintegration.StartupDisabled {
		t.Fatalf("expected systemd-only login after takeover: %+v, %v", state, err)
	}
	if err := set(shellintegration.StartupGUI); err != nil {
		t.Fatal(err)
	}
	original := read()
	failDisable = true
	if err := set(shellintegration.StartupDisabled); !errors.Is(err, rejected) || read() != original || !state.Enabled {
		t.Fatalf("failed disable did not restore the exact entry: %+v, %v", state, err)
	}
	failDisable = false
	if err := set(shellintegration.StartupDisabled); err != nil || state.Enabled || read().Mode != shellintegration.StartupDisabled {
		t.Fatalf("retry did not disable both entries: %+v, %v", state, err)
	}
	state.RegistrationKnown = false
	if intent := startupIntent(layout, state, original); intent != shellintegration.StartupConflict {
		t.Fatalf("unknown registration appeared as %q", intent)
	}
}
