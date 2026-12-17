package main

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/winservice"
)

func TestOperatorRegistrationCodes(t *testing.T) {
	for _, tc := range []struct {
		action     string
		registered bool
		err        error
		code       string
	}{
		{"grant", false, nil, ""},
		{"revoke", true, nil, ""},
		{"grant", true, nil, "operator_already_registered"},
		{"revoke", false, nil, "operator_not_registered"},
		{"unknown", true, nil, "invalid_arguments"},
		{"grant", false, errors.Join(winservice.ErrAccessDenied, winservice.ErrOperatorRecoveryRequired), "operator_recovery_required"},
		{"revoke", false, winservice.ErrOperatorMismatch, "operator_account_mismatch"},
		{"grant", false, winservice.ErrAccessDenied, "operator_registration_unverified"},
		{"revoke", false, windows.ERROR_NONE_MAPPED, "operator_registration_unverified"},
	} {
		if code := operatorRegistrationCode(tc.action, tc.registered, tc.err); code != tc.code {
			t.Errorf("%s registered=%t error=%v: got %q, want %q", tc.action, tc.registered, tc.err, code, tc.code)
		}
	}
}
