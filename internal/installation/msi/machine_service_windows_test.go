package msi

import (
	"crypto/rand"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

func TestMachineServiceOwnership(t *testing.T) {
	const daemon = `C:\Program Files\Sidravia\sidraviad.exe`
	const command = `"` + daemon + `" --windows-service Sidravia`
	owned := mgr.Config{
		BinaryPathName: command, ServiceStartName: `NT SERVICE\Sidravia`,
		ServiceType: windows.SERVICE_WIN32_OWN_PROCESS, StartType: mgr.StartManual,
		ErrorControl: mgr.ErrorNormal, DisplayName: "Sidravia",
	}
	if err := VerifyMachineService(owned, daemon); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mgr.Config){
		"other binary":        func(c *mgr.Config) { c.BinaryPathName = `C:\Other\sidraviad.exe --windows-service Sidravia` },
		"ambiguous path":      func(c *mgr.Config) { c.BinaryPathName = daemon + " --windows-service Sidravia" },
		"extra argument":      func(c *mgr.Config) { c.BinaryPathName += " extra" },
		"other dispatcher":    func(c *mgr.Config) { c.BinaryPathName = `"` + daemon + `" --windows-service Other` },
		"other identity":      func(c *mgr.Config) { c.ServiceStartName = "LocalSystem" },
		"shared process":      func(c *mgr.Config) { c.ServiceType = windows.SERVICE_WIN32_SHARE_PROCESS },
		"automatic":           func(c *mgr.Config) { c.StartType = mgr.StartAutomatic },
		"external dependency": func(c *mgr.Config) { c.Dependencies = []string{"Other"} },
	} {
		t.Run(name, func(t *testing.T) {
			foreign := owned
			change(&foreign)
			if VerifyMachineService(foreign, daemon) == nil {
				t.Fatal("accepted a conflicting service")
			}
		})
	}
}

func TestRegistrationMustBeAbsent(t *testing.T) {
	path := `Software\SidraviaTest-` + rand.Text()
	root := registry.CURRENT_USER
	if err := requireRegistrationAbsent(root, path); err != nil {
		t.Fatal(err)
	}
	key, exists, err := registry.CreateKey(root, path, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := key.Close(); err != nil {
			t.Error(err)
		}
		if !exists {
			if err := registry.DeleteKey(root, path); err != nil {
				t.Error(err)
			}
		}
	}()
	if exists {
		t.Fatal("test key already exists")
	}
	for _, value := range []string{"", "OperatorSID", "Runtime"} {
		if value != "" {
			if err := key.SetStringValue(value, "fixture"); err != nil {
				t.Fatal(err)
			}
		}
		if err := requireRegistrationAbsent(root, path); !errors.Is(err, ErrMachineRegistrationPresent) {
			t.Fatalf("registration through %q: %v", value, err)
		}
		if value != "" {
			if got, _, err := key.GetStringValue(value); err != nil || got != "fixture" {
				t.Fatalf("modified %s: %q, %v", value, got, err)
			}
		}
	}
}

func TestServiceTargetRejectsUninstalledProcess(t *testing.T) {
	if _, _, err := InstalledServiceTarget(); !errors.Is(err, ErrMachineOwnerMismatch) {
		t.Fatalf("test executable accepted or unexpected error: %v", err)
	}
}
