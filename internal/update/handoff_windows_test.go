//go:build windows

package update

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMSIWorkerDecision(t *testing.T) {
	for _, expectation := range []struct {
		name           string
		proceed, abort bool
		allowed        bool
	}{
		{name: "proceed", proceed: true, allowed: true},
		{name: "abort", abort: true},
		{name: "abort wins", proceed: true, abort: true},
		{name: "timed out"},
	} {
		t.Run(expectation.name, func(t *testing.T) {
			proceed, err := windows.CreateEvent(nil, 1, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(proceed)
			abort, err := windows.CreateEvent(nil, 1, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(abort)
			if expectation.proceed {
				if err := windows.SetEvent(proceed); err != nil {
					t.Fatal(err)
				}
			}
			if expectation.abort {
				if err := windows.SetEvent(abort); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			allowed, err := waitUpdateDecision(ctx, proceed, abort)
			if allowed != expectation.allowed || (!expectation.proceed && !expectation.abort) != errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("decision = %t, %v", allowed, err)
			}
		})
	}
}
