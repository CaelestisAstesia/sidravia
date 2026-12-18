package application

import (
	"errors"

	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/ipc/contract"
)

func credentialRequestError(err error) *contract.Error {
	var code credentialstore.Code
	if !errors.As(err, &code) {
		return nil
	}
	// Causes can be joined. Prefer the recognized status and never publish
	// an unknown adapter code as a public error identifier.
	switch {
	case errors.Is(err, credentialstore.CodeMissing):
		return &contract.Error{Code: string(credentialstore.CodeMissing), Message: "saved credential is missing; enter the password again"}
	case errors.Is(err, credentialstore.CodeLocked):
		return &contract.Error{Code: string(credentialstore.CodeLocked), Message: "system keyring is locked; unlock it and retry"}
	case errors.Is(err, credentialstore.CodeUnavailable):
		return &contract.Error{Code: string(credentialstore.CodeUnavailable), Message: "system keyring is temporarily unavailable"}
	case errors.Is(err, credentialstore.CodeNoProvider):
		return &contract.Error{Code: string(credentialstore.CodeNoProvider), Message: "system keyring is not available in this environment"}
	case errors.Is(err, credentialstore.CodeUnsupported):
		return &contract.Error{Code: string(credentialstore.CodeUnsupported), Message: "system keyring is not available in this environment"}
	case errors.Is(err, credentialstore.CodeTimeout):
		return &contract.Error{Code: string(credentialstore.CodeTimeout), Message: "credential operation timed out"}
	case errors.Is(err, credentialstore.CodeCanceled):
		return &contract.Error{Code: string(credentialstore.CodeCanceled), Message: "credential operation was canceled"}
	case errors.Is(err, credentialstore.CodeHelperFailure):
		return &contract.Error{Code: string(credentialstore.CodeHelperFailure), Message: "credential helper is missing or failed"}
	case errors.Is(err, credentialstore.CodeInsecureTransport):
		return &contract.Error{Code: string(credentialstore.CodeInsecureTransport), Message: "system keyring could not establish an encrypted session"}
	case errors.Is(err, credentialstore.CodeInvalidRequest):
		return &contract.Error{Code: contract.ErrorCodeInvalidArgument, Message: "invalid credential request"}
	default:
		return &contract.Error{Code: string(credentialstore.CodeFailure), Message: "credential operation failed"}
	}
}
