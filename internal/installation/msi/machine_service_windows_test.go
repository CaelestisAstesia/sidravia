package msi

import (
	"testing"

	"golang.org/x/sys/windows"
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
	if err := verifyMachineService(owned, daemon); err != nil {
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
			if verifyMachineService(foreign, daemon) == nil {
				t.Fatal("accepted a conflicting service")
			}
		})
	}
}
