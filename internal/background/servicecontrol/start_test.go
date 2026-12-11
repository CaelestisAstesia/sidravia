package servicecontrol

import (
	"context"
	"errors"
	"testing"
)

func TestConfirmStartCompensatesOnlyOwnedStart(t *testing.T) {
	failure := errors.New("wrong endpoint generation")
	stopFailure := errors.New("service stop not confirmed")

	for _, test := range []struct {
		name         string
		owned        bool
		readinessErr error
		wantUndo     bool
	}{
		{name: "ready and owned", owned: true},
		{name: "unconfirmed and already running", readinessErr: failure},
		{name: "unconfirmed and started here", owned: true, readinessErr: failure, wantUndo: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			undidStart := false
			var undo func() error
			if test.owned {
				undo = func() error {
					undidStart = true
					return stopFailure
				}
			}
			result := ConfirmStart(t.Context(), func(context.Context) error { return test.readinessErr }, undo)
			if !errors.Is(result, test.readinessErr) || errors.Is(result, stopFailure) != test.wantUndo || undidStart != test.wantUndo {
				t.Fatalf("result = %v, compensated = %v, want readiness cause %v, compensated = %v", result, undidStart, test.readinessErr, test.wantUndo)
			}
		})
	}
}
