// Package credentialstore adapts platform credential services for configstore.
// It does not choose a storage mode or own references and transactions.
package credentialstore

import (
	"context"
	"errors"

	productlayout "sidravia/internal/installation/layout"
)

const MaxSecretBytes = 2560

type Reference string

func (ref Reference) Valid() bool { return ref.valid() }

func (ref Reference) valid() bool {
	if len(ref) != 32 {
		return false
	}
	for i := 0; i < len(ref); i++ {
		b := ref[i]
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

type Backend interface {
	Read(context.Context, Reference) ([]byte, error)
	Put(context.Context, Reference, []byte) error
	Delete(context.Context, Reference) error
	Unlock(context.Context, Reference) error
}

// ChangeWatcher is optional; it reports a reason to repeat a read, not a
// stored credential state. The caller owns retry and cancellation policy.
type ChangeWatcher interface {
	WaitForChange(context.Context, Reference) error
}

func New(layout productlayout.Layout) Backend { return newBackend(layout) }

type Code string

const (
	CodeMissing           Code = "credential_missing"
	CodeLocked            Code = "credential_locked"
	CodeUnavailable       Code = "credential_store_unavailable"
	CodeNoProvider        Code = "credential_store_no_provider"
	CodeTimeout           Code = "credential_store_timeout"
	CodeCanceled          Code = "credential_operation_canceled"
	CodeFailure           Code = "credential_store_failure"
	CodeInvalidRequest    Code = "credential_invalid_request"
	CodeInsecureTransport Code = "credential_insecure_transport"
	CodeHelperFailure     Code = "credential_helper_failure"
	CodeUnsupported       Code = "credential_store_unsupported"
)

// ErrOperationNotStarted identifies a mutation which the backend knows
// was never submitted. A stable public failure code accompanies it.
var ErrOperationNotStarted = errors.New("credential operation was not submitted")

func (code Code) Error() string { return string(code) }

func failure(code Code) error { return code }

func contextFailure(ctx context.Context) error {
	switch {
	case ctx == nil:
		return failure(CodeInvalidRequest)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failure(CodeTimeout)
	case ctx.Err() != nil:
		return failure(CodeCanceled)
	default:
		return nil
	}
}
