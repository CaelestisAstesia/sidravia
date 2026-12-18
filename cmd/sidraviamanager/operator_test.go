package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestOperatorRejectsExternalTarget(t *testing.T) {
	for _, args := range [][]string{
		nil, {"set"}, {"set", "--interactive"},
		{"automatic", "--sid", "S-1-5-18"}, {"manual", "--interactive", "other"},
		{"automatic", "--confirm", "token"}, {"grant", "--interactive", "sid"},
		{"grant", "--interactive-self", ""}, {"grant", "S-1-5-18"},
		{"revoke", "--sid", "S-1-5-18"}, {"grant", "--directory", "C:\\Other"},
		{"grant", "--confirm"}, {"grant", "--confirm", ""}, {"revoke", "--confirm", "token", "extra"},
	} {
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

func TestStartupOperatorPreviewArguments(t *testing.T) {
	for _, action := range []string{"automatic", "manual"} {
		var out bytes.Buffer
		var result struct {
			Code    string
			Applied bool
		}
		exit := runOperator([]string{action}, &out)
		if exit == 2 || json.Unmarshal(out.Bytes(), &result) != nil || result.Code == "invalid_arguments" || result.Applied {
			t.Fatalf("invalid preview for %s: %s", action, out.String())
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

func TestInteractiveOperatorRequiresCurrentConfirmedSelf(t *testing.T) {
	for _, action := range []string{"grant", "revoke", "automatic", "manual"} {
		for _, tc := range []struct {
			name                          string
			exit, reads, prompts, applies int
		}{
			{"direct", 0, 2, 1, 1},
			{"elevated-child", 0, 2, 1, 1},
			{"unknown-target", 1, 1, 0, 0},
			{"different-user", 1, 1, 0, 0},
			{"cancel", 3, 1, 1, 0},
			{"prompt-error", 1, 1, 1, 0},
			{"service-started", 1, 2, 1, 0},
			{"sid-changed", 1, 2, 1, 0},
			{"installation-changed", 1, 2, 1, 0},
			{"failed-to-apply", 1, 2, 1, 1},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				initial := operatorTarget{Action: action, SID: "S-1-5-21-1234", Product: "msi", Version: "0.8", Executable: "daemon"}
				expected := initial.SID
				switch tc.name {
				case "direct":
					expected = ""
				case "different-user":
					expected = "S-1-5-21-4321"
				}
				reads, prompts, applies := 0, 0, 0
				resolve := func(op string) (operatorTarget, string) {
					reads++
					if op != action {
						t.Fatalf("unexpected action %q", op)
					}
					current := initial
					if tc.name == "unknown-target" {
						return operatorTarget{}, "machine_installation_unverified"
					}
					if reads == 2 {
						switch tc.name {
						case "service-started":
							return operatorTarget{}, "service_not_stopped"
						case "installation-changed":
							current.installation = "new"
						case "sid-changed":
							current.SID = "other"
						}
					}
					return current, ""
				}
				ask := func(target operatorTarget) (bool, error) {
					prompts++
					if target != initial {
						t.Fatal("unexpected preview")
					}
					if tc.name == "prompt-error" {
						return false, errors.New("prompt failed")
					}
					return tc.name != "cancel", nil
				}
				apply := func(target operatorTarget) error {
					applies++
					if target != initial || reads != 2 || prompts != 1 {
						t.Fatal("unverified operation")
					}
					if tc.name == "failed-to-apply" {
						return errors.New("operation failed")
					}
					return nil
				}
				exit := runInteractiveOperator(action, expected, resolve, ask, apply)
				if exit != tc.exit || reads != tc.reads || prompts != tc.prompts || applies != tc.applies {
					t.Fatalf("exit=%d reads=%d prompts=%d applies=%d", exit, reads, prompts, applies)
				}
			})
		}
	}
}
