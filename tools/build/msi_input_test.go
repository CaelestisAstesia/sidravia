package main

import "testing"

func TestWindowsInstallerVersion(t *testing.T) {
	for _, example := range []struct {
		version, installer string
		fileBuild          int
	}{
		{"0.6.0-alpha.0", "0.6.1", 1},
		{"0.6.0-beta.61", "0.6.126", 126},
		{"0.6.0-dev.msi.3", "0.6.132", 132},
		{"0.6.0-rc.61", "0.6.254", 254},
		{"0.6.0", "0.6.255", 255},
		{"0.6.1-alpha.0", "0.6.257", 1},
		{"255.255.255", "255.255.65535", 255},
		{"0.6.0-dev.rc.1", "", 0},
		{"0.6.0-rc.-1", "", 0},
		{"0.6.0-rc.62", "", 0},
		{"0.6.0-rc.01", "", 0},
		{"0.6.256", "", 0},
		{"256.6.0", "", 0},
	} {
		t.Run(example.version, func(t *testing.T) {
			got, build, err := windowsInstallerVersion(example.version)
			if (err != nil) != (example.installer == "") || got != example.installer || build != example.fileBuild {
				t.Fatalf("got version %q, file build %d and error %v", got, build, err)
			}
		})
	}
}
