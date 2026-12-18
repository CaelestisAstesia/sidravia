package msi

import (
	"os"
	"testing"
)

func TestPackageScope(t *testing.T) {
	for _, tc := range []struct {
		name        string
		upgradeCode string
		allUsers    string
		want        Scope
	}{
		{"user", "{54EBA942-659C-4599-B4C0-5099F2DF81E6}", "", PerUser},
		{"machine", "{F9DA4892-E480-5FEF-AA84-E438BBFABC88}", "1", PerMachine},
		{"user-family-machine", "{54EBA942-659C-4599-B4C0-5099F2DF81E6}", "1", 0},
		{"machine-family-user", "{F9DA4892-E480-5FEF-AA84-E438BBFABC88}", "", 0},
		{"dual", "{F9DA4892-E480-5FEF-AA84-E438BBFABC88}", "2", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]string{
				"ProductCode":    "{CC401E91-6C44-4E8A-9828-F929D26D2212}",
				"ProductVersion": "1.0.0",
				"UpgradeCode":    tc.upgradeCode,
			}
			if tc.allUsers != "" {
				fields["ALLUSERS"] = tc.allUsers
			}
			for _, scope := range []Scope{PerUser, PerMachine} {
				f, err := scope.family()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.packageProduct(fields); (err == nil) != (scope == tc.want) {
					t.Fatalf("scope %d: %v", scope, err)
				}
				for _, value := range []string{"", "1"} {
					fields["MSIINSTALLPERUSER"] = value
					if _, err := f.packageProduct(fields); err == nil {
						t.Fatalf("scope %d accepted MSIINSTALLPERUSER=%q", scope, value)
					}
				}
				delete(fields, "MSIINSTALLPERUSER")
			}
		})
	}
}

// Supply built packages on Windows to exercise the Installer database itself.
func TestNativePackageScope(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want Scope
	}{
		{"SIDRAVIA_TEST_USER_MSI", PerUser},
		{"SIDRAVIA_TEST_MACHINE_MSI", PerMachine},
	} {
		t.Run(tc.env, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Skip("no MSI supplied")
			}
			product, err := tc.want.ReadPackage(path)
			if err != nil {
				t.Fatal(err)
			}
			user, err := ReadPackage(path)
			if tc.want == PerMachine && err == nil {
				t.Fatal("user updater accepted machine package")
			}
			if tc.want == PerUser {
				if err != nil || user != product {
					t.Fatalf("user updater: %v %v", user, err)
				}
				if _, err := PerMachine.ReadPackage(path); err == nil {
					t.Fatal("machine accepted user package")
				}
			}
		})
	}
}
