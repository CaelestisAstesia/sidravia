package winservice

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sidravia/internal/installation/msi"
)

func TestSCMControllerInput(t *testing.T) {
	for _, name := range []string{"", " ", "Sidravia/other", "Sidravia\\other", "Sidravia\x00other", strings.Repeat("a", 257)} {
		if _, err := NewController(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("expected invalid name with %d bytes, got %v", len(name), err)
		}
	}
	if _, err := NewController(strings.Repeat("a", 256)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	controller, err := NewController("Sidravia-test-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, started, err := controller.Start(ctx); started || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled start: started=%t err=%v", started, err)
	}
	if _, stopped, err := controller.Stop(ctx); stopped || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop: submitted=%t err=%v", stopped, err)
	}
	if _, err := controller.Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled status: %v", err)
	}
}

func TestInstalledControllerInput(t *testing.T) {
	for _, path := range []string{"", "sidraviad.exe", `C:sidraviad.exe`, `C:\Service\other.exe`, `C:\Service\..\sidraviad.exe`, `\\server\share\sidraviad.exe`, "C:\\Service\\\x00\\sidraviad.exe"} {
		if _, err := NewInstalledController(path); !errors.Is(err, msi.ErrMachineOwnerMismatch) {
			t.Errorf("unexpected result for invalid installed executable %q: %v", path, err)
		}
	}
	controller, err := NewInstalledController(`C:\Program Files\Sidravia\sidraviad.exe`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := controller.Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled status reached SCM")
	}
	for _, action := range []func(context.Context) (Status, bool, error){controller.Start, controller.Stop} {
		if _, submitted, err := action(ctx); submitted || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled installed action: submitted=%t, err=%v", submitted, err)
		}
	}
}
