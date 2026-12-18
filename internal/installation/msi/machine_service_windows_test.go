package msi

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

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
	t.Run("automatic_allowed", func(t *testing.T) {
		automatic := owned
		automatic.StartType = mgr.StartAutomatic
		if err := VerifyMachineService(automatic, daemon); err != nil {
			t.Fatal(err)
		}
	})
	for name, change := range map[string]func(*mgr.Config){
		"other binary":        func(c *mgr.Config) { c.BinaryPathName = `C:\Other\sidraviad.exe --windows-service Sidravia` },
		"ambiguous path":      func(c *mgr.Config) { c.BinaryPathName = daemon + " --windows-service Sidravia" },
		"extra argument":      func(c *mgr.Config) { c.BinaryPathName += " extra" },
		"other dispatcher":    func(c *mgr.Config) { c.BinaryPathName = `"` + daemon + `" --windows-service Other` },
		"other identity":      func(c *mgr.Config) { c.ServiceStartName = "LocalSystem" },
		"shared process":      func(c *mgr.Config) { c.ServiceType = windows.SERVICE_WIN32_SHARE_PROCESS },
		"disabled":            func(c *mgr.Config) { c.StartType = mgr.StartDisabled },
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
	t.Run("registration", func(t *testing.T) {
		key := createRegistrationFixture(t, root, path)
		blocked := func() {
			t.Helper()
			if err := requireRegistrationAbsent(root, path); !errors.Is(err, ErrMachineRegistrationPresent) {
				t.Fatalf("MSI preflight accepted an existing registration or returned an unexpected error: %v", err)
			}
		}
		blocked() // An incomplete registration cannot be taken over.
		for _, value := range []string{"OperatorSID", "PreviousServiceDACL"} {
			if err := key.SetStringValue(value, "fixture"); err != nil {
				t.Fatal(err)
			}
			blocked()
		}
		t.Run("stale publication", func(t *testing.T) {
			rt := createRegistrationFixture(t, key, "Runtime")
			blocked()
			if err := rt.SetBinaryValue("Publication", []byte("stale")); err != nil {
				t.Fatal(err)
			}
			blocked()
			if got, _, err := rt.GetBinaryValue("Publication"); err != nil || string(got) != "stale" {
				t.Fatalf("preflight changed the runtime record: %v", err)
			}
		})
		// Removing Runtime alone must not imply that revocation completed.
		blocked()
		for _, value := range []string{"OperatorSID", "PreviousServiceDACL"} {
			if got, _, err := key.GetStringValue(value); err != nil || got != "fixture" {
				t.Fatalf("preflight changed %s: %v", value, err)
			}
		}
	})
	if err := requireRegistrationAbsent(root, path); err != nil {
		t.Fatalf("registration removed but preflight still blocked: %v", err)
	}
}

func createRegistrationFixture(t *testing.T, root registry.Key, path string) registry.Key {
	t.Helper()
	key, exists, err := registry.CreateKey(root, path, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := key.Close(); err != nil {
			t.Error(err)
		}
		if !exists {
			if err := registry.DeleteKey(root, path); err != nil {
				t.Error(err)
			}
		}
	})
	if exists {
		t.Fatal("test key already exists")
	}
	return key
}

func TestServiceTargetRejectsUninstalledProcess(t *testing.T) {
	if _, _, err := InstalledServiceTarget(); !errors.Is(err, ErrMachineOwnerMismatch) {
		t.Fatalf("test executable accepted or unexpected error: %v", err)
	}
}

func TestMachineGenerationSnapshot(t *testing.T) {
	const code = "{E624FA0B-CB26-5112-83BD-2279B570F3F2}"
	path := `Software\SidraviaTest-` + rand.Text()
	key := createRegistrationFixture(t, registry.CURRENT_USER, path)
	reader, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	reject := func() {
		t.Helper()
		if stamp, err := machineGenerationSnapshot(reader, code); err == nil || stamp != "" {
			t.Fatal("accepted absent or malformed generation")
		}
	}
	reject()
	if err := key.SetBinaryValue(code, []byte("manual")); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := key.SetStringValue(code, "invalid"); err != nil {
		t.Fatal(err)
	}
	reject()
	var previous string
	for _, marker := range []string{"manual", "0123456789abcdef0123456789abcdef"} {
		if err := key.SetStringValue(code, marker); err != nil {
			t.Fatal(err)
		}
		first, err := machineGenerationSnapshot(reader, code)
		if err != nil || first == "" || first == previous {
			t.Fatalf("generation not bound: %v", err)
		}
		second, err := machineGenerationSnapshot(reader, code)
		if err != nil || first != second {
			t.Fatalf("unstable preview: %v", err)
		}
		previous = first
	}

	// A reinstall can repeat the same marker. Wait for an observable key
	// change rather than assuming a particular registry clock resolution.
	before, err := key.Stat()
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); ; {
		if err := key.SetStringValue("other", rand.Text()); err != nil {
			t.Fatal(err)
		}
		after, err := key.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if !before.ModTime().Equal(after.ModTime()) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("registry key write time did not advance")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if changed, err := machineGenerationSnapshot(reader, code); err != nil || changed == previous {
		t.Fatalf("unchanged marker hid a modified registration: %v", err)
	}
}
