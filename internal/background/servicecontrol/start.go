// Package servicecontrol owns post-operation checks common to service managers.
// Each platform owns service admission, process identity and the native action.
package servicecontrol

import (
	"context"
	"errors"
)

// ConfirmStart checks the expected application endpoint after the OS manager
// reports a successful start or an already running service. Undo is optional
// and may be supplied only for a start owned by this operation. It must use its
// own bounded context because readiness can fail after ctx has expired.
func ConfirmStart(ctx context.Context, ready func(context.Context) error, undo func() error) error {
	err := ready(ctx)
	if err != nil && undo != nil {
		return errors.Join(err, undo())
	}
	return err
}
