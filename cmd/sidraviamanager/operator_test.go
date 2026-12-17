package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestOperatorRejectsExternalTarget(t *testing.T) {
	for _, args := range [][]string{nil, {"set"}, {"grant", "S-1-5-18"}, {"revoke", "--sid", "S-1-5-18"}, {"grant", "--directory", "C:\\Other"}, {"grant", "--confirm"}, {"grant", "--confirm", ""}, {"revoke", "--confirm", "token", "extra"}} {
		var out bytes.Buffer
		var result struct {
			OK, Applied bool
			Code        string
		}
		if runOperator(args, &out) != 2 || json.Unmarshal(out.Bytes(), &result) != nil || result.OK || result.Applied || result.Code != "invalid_arguments" {
			t.Fatalf("args %v: %s", args, out.String())
		}
	}
}

func TestOperatorConfirmationBindsTarget(t *testing.T) {
	target := operatorTarget{"grant", "S-1-5-21-1", "product", "0.8.1", "daemon", "manual/first"}
	token := target.confirmation()
	if len(token) != 64 || token != target.confirmation() {
		t.Fatal("invalid confirmation")
	}
	for i := range 6 {
		changed := target
		fields := []*string{&changed.Action, &changed.SID, &changed.Product, &changed.Version, &changed.Executable, &changed.installation}
		*fields[i] += "x"
		if token == changed.confirmation() {
			t.Fatalf("unbound field %d", i)
		}
	}
}
