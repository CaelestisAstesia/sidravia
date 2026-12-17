package main

import (
	"errors"
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/winservice"
	"sidravia/internal/process/winproc"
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

func TestOperatorInitiatorGeneration(t *testing.T) {
	created, err := winproc.CreationTime(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(os.Getpid())
	for _, args := range [][]string{{"0", "0"}, {pid, "0"}, {pid, "other"}, {pid, strconv.FormatUint(created+1, 10)}} {
		if p := operatorInitiator(args); p != nil {
			p.Close()
			t.Fatal("accepted invalid process generation")
		}
	}
	p := operatorInitiator([]string{pid, strconv.FormatUint(created, 10)})
	if windows.GetCurrentProcessToken().IsElevated() {
		if p != nil {
			p.Close()
			t.Fatal("elevated process cannot initiate a filtered request")
		}
		return
	}
	if p == nil {
		t.Fatal("failed to observe initiating process")
	}
	defer p.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || p.SID != user.User.Sid.String() || !p.Running() {
		t.Fatal("initiating process identity not bound")
	}
}
