package winservice

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestOperatorControlPermissions(t *testing.T) {
	const user = "S-1-5-21-123-456-789-1010"
	for _, invalid := range []string{"", "BA", user + ")(A;;GA;;;WD"} {
		if _, err := operatorACL(invalid); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("accepted invalid operator %q: %v", invalid, err)
		}
	}
	grant, err := operatorACL(user)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, rights string
		matches      bool
	}{
		{"start stop query status and config", "0x35", true},
		{"missing query config", "0x34", false},
		{"extra change config", "0x37", false},
		{"missing stop", "0x15", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := windows.SecurityDescriptorFromString("D:(A;;0xf01ff;;;BA)(A;;0xf01ff;;;SY)(A;;" + tc.rights + ";;;" + user + ")")
			if err != nil {
				t.Fatal(err)
			}
			if sameDACL(grant, want) != tc.matches {
				t.Fatal("unexpected service rights")
			}
		})
	}
	other, err := operatorACL("S-1-5-21-123-456-789-1011")
	if err != nil || sameDACL(grant, other) {
		t.Fatal("distinct operators must not authorize the same change")
	}
	if err := localAdministrator("S-1-5-18"); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("SYSTEM should not be an operator: %v", err)
	}
}

func TestOperatorGrantRequiresConfirmation(t *testing.T) {
	for _, sid := range []string{"S-1-5-18", "S-1-5-32-544", "S-1-5-21-123-456-789-1010"} {
		if err := GrantOperator("", "", sid); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("unexpected grant for %s: %v", sid, err)
		}
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		if _, err := ElevatedOperatorSID(); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("unelevated setup: %v", err)
		}
	}
	for _, op := range []func(string, string, string) error{GrantOperator, RevokeOperator} {
		if err := op("", "", ""); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("missing explicit confirmation: %v", err)
		}
	}
}

func TestOperatorRevocationAfterCrash(t *testing.T) {
	for _, tc := range []struct {
		name    string
		subkeys uint32
		values  []string
		allow   bool
	}{
		{"clean stop", 0, nil, true},
		{"crashed service", 0, []string{"Publication"}, true},
		{"unrecognized value", 0, []string{"Other"}, false},
		{"default value", 0, []string{""}, false},
		{"additional value", 0, []string{"Publication", "Other"}, false},
		{"unexpected subkey", 1, nil, false},
		{"crash with subkey", 1, []string{"Publication"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if removableRuntime(tc.subkeys, tc.values) != tc.allow {
				t.Fatal("unexpected runtime deletion decision")
			}
		})
	}
}
