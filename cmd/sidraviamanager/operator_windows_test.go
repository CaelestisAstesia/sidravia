package main

import (
	"errors"
	"testing"

	"sidravia/internal/background/winservice"
)

func TestOperatorRegistrationCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{nil, ""},
		{errors.Join(winservice.ErrAccessDenied, winservice.ErrOperatorRecoveryRequired), "operator_recovery_required"},
		{winservice.ErrOperatorMismatch, "operator_account_mismatch"},
		{winservice.ErrAccessDenied, "operator_registration_unverified"},
	} {
		if code := operatorRegistrationCode(tc.err); code != tc.code {
			t.Errorf("%v: got %q, want %q", tc.err, code, tc.code)
		}
	}
}
