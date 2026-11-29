//go:build !linux && !windows

package credentialstore

import (
	"context"

	productlayout "sidravia/internal/installation/layout"
)

type unsupportedBackend struct{}

func newBackend(productlayout.Layout) Backend { return unsupportedBackend{} }

func (unsupportedBackend) Read(context.Context, Reference) ([]byte, error) {
	return nil, CodeUnsupported
}

func (unsupportedBackend) Put(context.Context, Reference, []byte) error { return CodeUnsupported }

func (unsupportedBackend) Delete(context.Context, Reference) error { return CodeUnsupported }

func (unsupportedBackend) Unlock(context.Context, Reference) error { return CodeUnsupported }
