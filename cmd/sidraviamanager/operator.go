package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
)

type operatorTarget struct {
	Action       string `json:"action,omitempty"`
	SID          string `json:"operatorSID,omitempty"`
	Product      string `json:"productCode,omitempty"`
	Version      string `json:"productVersion,omitempty"`
	Executable   string `json:"executable,omitempty"`
	installation string // internal freshness check, never a caller-provided identity
}

func (target operatorTarget) confirmation() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("sidravia-operator-v2\x00"+target.Action+"\x00"+target.SID+"\x00"+target.Product+"\x00"+target.Version+"\x00"+target.Executable+"\x00"+target.installation)))
}

func startupAction(action string) bool {
	return action == "automatic" || action == "manual"
}

func validOperatorAction(action string) bool {
	return action == "grant" || action == "revoke" || startupAction(action)
}

func runOperator(args []string, out io.Writer) int {
	if len(args) >= 2 && validOperatorAction(args[0]) {
		// A UAC launch may have no usable stdout. The caller consumes only
		// the process exit code and refreshes service state independently.
		switch {
		case len(args) == 2 && args[1] == "--interactive":
			return requestInteractiveOperator(args[0], nil)
		case len(args) == 4 && args[1] == "--interactive-self":
			return requestInteractiveOperator(args[0], args[2:])
		}
	}
	result := struct {
		operatorTarget
		SchemaVersion int    `json:"schemaVersion"`
		OK            bool   `json:"ok"`
		Applied       bool   `json:"applied"`
		Code          string `json:"code,omitempty"`
		Confirmation  string `json:"confirmation,omitempty"`
	}{SchemaVersion: 1}
	finish := func(code string, status int) int {
		result.OK = status == 0
		result.Code = code
		if err := json.NewEncoder(out).Encode(result); err != nil {
			return 1
		}
		return status
	}
	if (len(args) != 1 && (len(args) != 3 || args[1] != "--confirm" || len(args[2]) != 64)) || !validOperatorAction(args[0]) {
		return finish("invalid_arguments", 2)
	}
	target, code := currentOperatorTarget(args[0])
	if code != "" {
		return finish(code, 1)
	}
	result.operatorTarget = target
	if len(args) == 1 {
		result.Confirmation = target.confirmation()
		return finish("", 0)
	}
	if args[2] != target.confirmation() {
		return finish("confirmation_mismatch", 1)
	}
	if err := applyOperator(target); err != nil {
		return finish("operator_change_failed", 1)
	}
	result.Applied = true
	return finish("", 0)
}

// Interactive approval is bound to the same target as a CLI preview. Never
// retain a service handle or hold the registration lock while waiting for a decision.
func runInteractiveOperator(action, expectedSID string, resolve func(string) (operatorTarget, string), ask func(operatorTarget) (bool, error), apply func(operatorTarget) error) int {
	target, code := resolve(action)
	// The initiating SID can only restrict the actual elevated account.
	// It never selects the recipient of a grant.
	if code != "" || (expectedSID != "" && expectedSID != target.SID) {
		return 1
	}
	approved, err := ask(target)
	if err != nil {
		return 1
	}
	if !approved {
		return 3
	}
	current, code := resolve(action)
	if code != "" || current != target {
		return 1
	}
	if err := apply(current); err != nil {
		return 1
	}
	return 0
}
