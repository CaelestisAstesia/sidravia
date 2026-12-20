package main

import (
	"errors"
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/userservice"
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
		{"automatic", true, nil, ""},
		{"manual", true, nil, ""},
		{"automatic", false, nil, "operator_not_registered"},
		{"manual", false, nil, "operator_not_registered"},
		{"automatic", false, winservice.ErrOperatorMismatch, "operator_account_mismatch"},
		{"manual", false, winservice.ErrOperatorRecoveryRequired, "operator_recovery_required"},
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

func TestOperatorActionAvailable(t *testing.T) {
	fresh := userservice.ServiceState{Supported: true, RegistrationKnown: true, OperatorAction: "install"}
	if !operatorActionAvailable("grant", fresh) || operatorActionAvailable("revoke", fresh) {
		t.Fatal("fresh application must allow only explicit service installation")
	}
	fresh.Registered = true
	if operatorActionAvailable("grant", fresh) {
		t.Fatal("contradictory install state")
	}

	state := userservice.ServiceState{Supported: true, RegistrationKnown: true, OperatorAction: "grant"}
	if !operatorActionAvailable("grant", state) || operatorActionAvailable("automatic", state) {
		t.Fatal("unregistered operator may only request a grant")
	}
	state.Registered = true
	state.OperatorAction = "revoke"
	state.StartupAction = "automatic"
	if !operatorActionAvailable("revoke", state) || !operatorActionAvailable("automatic", state) || operatorActionAvailable("manual", state) {
		t.Fatal("manual startup must allow revoke or switching to automatic")
	}
	state.Enabled = true
	if operatorActionAvailable("revoke", state) || operatorActionAvailable("automatic", state) || operatorActionAvailable("manual", state) {
		t.Fatal("stale actions must not trigger elevation")
	}
	state.StartupAction = "manual"
	if !operatorActionAvailable("manual", state) {
		t.Fatal("automatic startup must allow switching to manual")
	}
	state.Running = true
	if operatorActionAvailable("manual", state) {
		t.Fatal("running service must not allow a startup change")
	}
}
