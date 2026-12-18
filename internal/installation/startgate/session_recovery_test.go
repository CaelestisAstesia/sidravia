package startgate

import (
	"errors"
	"path/filepath"
	"testing"

	"sidravia/internal/installation/layout"
)

func TestSessionRecoveryPermissionIsConsumedBeforeStarting(t *testing.T) {
	const operation = "0123456789abcdef0123456789abcdef"
	const another = "1123456789abcdef0123456789abcdef"
	for _, start := range []struct {
		name      string
		operation string
	}{
		{"manual launch and exit before later recovery", ""},
		{"one recovery generation", operation},
	} {
		t.Run(start.name, func(t *testing.T) {
			dir := t.TempDir()
			target := layout.Layout{
				Mode: layout.ModeInstalled, ExecutableDirectory: dir,
				RuntimeInfoPath: filepath.Join(dir, "runtime.json"),
			}
			if err := ArmSessionRecovery(t.Context(), target, operation); err != nil {
				t.Fatal(err)
			}
			if err := CheckSessionRecovery(t.Context(), target, operation); err != nil {
				t.Fatalf("armed recovery failed preflight: %v", err)
			}
			if err := admitSessionRecovery(t.Context(), target, another); !errors.Is(err, ErrSessionRecoverySuperseded) {
				t.Fatalf("unrelated recovery operation: %v", err)
			}
			if err := admitSessionRecovery(t.Context(), target, start.operation); err != nil {
				t.Fatal(err)
			}
			if err := CheckSessionRecovery(t.Context(), target, operation); !errors.Is(err, ErrSessionRecoverySuperseded) {
				t.Fatalf("pending recovery was eligible after startup: %v", err)
			}
			if err := admitSessionRecovery(t.Context(), target, operation); !errors.Is(err, ErrSessionRecoverySuperseded) {
				t.Fatalf("pending recovery was replayed: %v", err)
			}
			if err := admitSessionRecovery(t.Context(), target, ""); err != nil {
				t.Fatalf("later ordinary startup failed: %v", err)
			}
			if err := ArmSessionRecovery(t.Context(), target, another); err != nil {
				t.Fatal(err)
			}
			if err := admitSessionRecovery(t.Context(), target, another); err != nil {
				t.Fatalf("next transaction did not arm: %v", err)
			}
		})
	}
}

func TestRecoveryLaunchMustComeFromArmedInstallation(t *testing.T) {
	dir := t.TempDir()
	target := layout.Layout{
		Mode: layout.ModeInstalled, ExecutableDirectory: filepath.Join(dir, "installed"),
		RuntimeInfoPath: filepath.Join(dir, "runtime.json"),
	}
	const operation = "0123456789abcdef0123456789abcdef"
	if err := admitSessionRecovery(t.Context(), target, operation); !errors.Is(err, ErrSessionRecoverySuperseded) {
		t.Fatalf("unarmed recovery admitted: %v", err)
	}
	if err := ArmSessionRecovery(t.Context(), target, operation); err != nil {
		t.Fatal(err)
	}
	different := target
	different.ExecutableDirectory = filepath.Join(dir, "other-installation")
	if err := admitSessionRecovery(t.Context(), different, operation); !errors.Is(err, ErrSessionRecoverySuperseded) {
		t.Fatalf("different installation admitted: %v", err)
	}
	different.Mode = layout.ModePortable
	if err := admitSessionRecovery(t.Context(), different, operation); !errors.Is(err, ErrSessionRecoverySuperseded) {
		t.Fatalf("portable installation admitted: %v", err)
	}
	if err := admitSessionRecovery(t.Context(), target, operation); err != nil {
		t.Fatalf("target no longer eligible: %v", err)
	}
}
