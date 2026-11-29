package application

import (
	"errors"

	"sidravia/internal/daemon/internal/application/internal/configstore/credentialstore"
	"sidravia/internal/ipc/contract"
)

func credentialRequestError(err error) *contract.Error {
	var code credentialstore.Code
	if !errors.As(err, &code) {
		return nil
	}
	var message string
	switch code {
	case credentialstore.CodeMissing:
		message = "saved credential is missing; enter the password again"
	case credentialstore.CodeLocked:
		message = "system keyring is locked; unlock it and retry"
	case credentialstore.CodeUnavailable:
		message = "system keyring is temporarily unavailable"
	case credentialstore.CodeNoProvider, credentialstore.CodeUnsupported:
		message = "system keyring is not available in this environment"
	case credentialstore.CodeTimeout:
		message = "credential operation timed out"
	case credentialstore.CodeCanceled:
		message = "credential operation was canceled"
	case credentialstore.CodeHelperFailure:
		message = "credential helper is missing or failed"
	case credentialstore.CodeInsecureTransport:
		message = "system keyring could not establish an encrypted session"
	case credentialstore.CodeInvalidRequest:
		return &contract.Error{Code: contract.ErrorCodeInvalidArgument, Message: "invalid credential request"}
	default:
		message = "credential operation failed"
	}
	return &contract.Error{Code: string(code), Message: message}
}

func retryableCredentialRead(err error) bool {
	return errors.Is(err, credentialstore.CodeLocked) ||
		errors.Is(err, credentialstore.CodeUnavailable) ||
		errors.Is(err, credentialstore.CodeNoProvider) ||
		errors.Is(err, credentialstore.CodeTimeout)
}

// AutomaticLoginFailureCode returns only the stable credential code for daemon
// diagnostics; raw provider errors never reach the log.
func AutomaticLoginFailureCode(err error) string {
	if failure := credentialRequestError(err); failure != nil {
		return failure.Code
	}
	return ""
}
