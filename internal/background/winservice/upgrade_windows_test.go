package winservice

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestUpgradeOperatorACL(t *testing.T) {
	const admins = "(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)"
	const system = "(A;;CCLCSWRPWPDTLOCRRC;;;SY)"
	const observer = "(A;;CCLCSWLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)"
	const baseline = "D:" + system + admins
	for _, tc := range []struct {
		name, sddl string
		ok         bool
	}{
		{"installed", baseline + observer, true},
		{"alternate order", "D:" + admins + system, true},
		{"unrestorable owner only", "O:BA", false},
		{"no administrator control", "D:" + system + observer, false},
		{"missing system", "D:" + admins, false},
		{"service group start", baseline + "(A;;RP;;;SU)", false},
		{"retained operator", baseline + "(A;;0x35;;;S-1-5-21-123-456-789-1010)", false},
		{"delegated configuration", baseline + "(A;;DC;;;WD)", false},
		{"delegated DACL", baseline + "(A;;WD;;;IU)", false},
		{"delegated custom control", baseline + "(A;;CR;;;WD)", false},
		{"denied access", "D:(D;;RP;;;BA)" + admins + system, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkUnmanagedACL(sd); (err == nil) != tc.ok {
				t.Fatalf("unexpected upgrade decision: %v", err)
			}
		})
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		if err := CheckUpgradeIntegrity(); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("non-SYSTEM integrity check: %v", err)
		}
	}
}
