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

func runOperator(args []string, out io.Writer) int {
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
	if (len(args) != 1 && (len(args) != 3 || args[1] != "--confirm" || len(args[2]) != 64)) || (args[0] != "grant" && args[0] != "revoke") {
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
