package winservice

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRegistrationPermissions(t *testing.T) {
	writer, err := windows.StringToSid("S-1-5-80-1-2-3-4-5")
	if err != nil {
		t.Fatal(err)
	}
	const base = "O:BAD:P(A;;KA;;;SY)(A;;KA;;;BA)(A;;KR;;;BU)"
	const set = "(A;;0x2001b;;;S-1-5-80-1-2-3-4-5)"
	for _, tc := range []struct {
		name, sddl string
		writer     *windows.SID
		allowed    bool
	}{
		{"admin registration", base, nil, true},
		{"service value writer", base + set, writer, true},
		{"service changes operator", base + set, nil, false},
		{"operator changes runtime", base + "(A;;KW;;;BU)", writer, false},
		{"service creates subkeys", base + "(A;;KW;;;S-1-5-80-1-2-3-4-5)", writer, false},
		{"untrusted owner", "O:BUD:P(A;;KA;;;BA)", nil, false},
		{"inheritable permissions", "O:BAD:(A;;KA;;;BA)", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			err = checkRegistrationACL(sd, tc.writer)
			if tc.allowed && err != nil || !tc.allowed && !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("allowed=%v, got %v", tc.allowed, err)
			}
		})
	}
}
