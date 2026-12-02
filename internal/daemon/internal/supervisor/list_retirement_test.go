package supervisor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"sidravia/internal/daemon/internal/session"
)

// Pause the first actor query after List has captured its candidates. No
// supervisor or actor mutex is held at the first context check in admission.
type pausedListContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	resume  chan struct{}
}

func (c *pausedListContext) Err() error {
	c.once.Do(func() {
		close(c.entered)
		select {
		case <-c.resume:
		case <-c.Context.Done():
		}
	})
	return c.Context.Err()
}

func TestListDuringSessionRetirement(t *testing.T) {
	for _, operation := range []string{"remove", "rollback", "unexpected closure", "failed rollback", "canceled"} {
		t.Run(operation, func(t *testing.T) {
			s := New(testSupervisorDeps())
			defer closeTestSupervisor(s)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			start := func() ID {
				t.Helper()
				id, _, err := s.StartResolved(ctx, testRuntimeDefinition(), session.SuspendAuthentication)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			a, b := start(), start()
			target, err := s.managed(a)
			if err != nil {
				t.Fatal(err)
			}
			listCtx, stop := context.WithCancel(ctx)
			defer stop()
			gate := &pausedListContext{Context: listCtx, entered: make(chan struct{}), resume: make(chan struct{})}
			type result struct {
				rows []Snapshot
				err  error
			}
			done := make(chan result, 1)
			go func() { rows, err := s.List(gate); done <- result{rows, err} }()
			select {
			case <-gate.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			switch operation {
			case "remove", "canceled":
				if err := s.Remove(ctx, a); err != nil {
					t.Fatal(err)
				}
			case "rollback":
				cause := errors.New("start failed")
				if err := s.rollbackNewSession(a, target, cause); err != cause {
					t.Fatal(err)
				}
			case "unexpected closure", "failed rollback":
				if err := target.actor.Shutdown(ctx); err != nil {
					t.Fatal(err)
				}
				if operation == "failed rollback" {
					if err := s.rollbackNewSession(a, target, errors.New("start failed")); !errors.Is(err, session.ErrAuthenticationSessionClosed) {
						t.Fatal(err)
					}
				}
			}
			if operation == "canceled" {
				stop()
			}
			close(gate.resume)
			got := <-done
			switch operation {
			case "unexpected closure", "failed rollback":
				if !errors.Is(got.err, session.ErrAuthenticationSessionClosed) {
					t.Fatalf("lost actor failure: %v", got.err)
				}
			case "canceled":
				if !errors.Is(got.err, context.Canceled) {
					t.Fatalf("lost caller cancellation: %v", got.err)
				}
			default:
				if got.err != nil || len(got.rows) != 1 || got.rows[0].AuthenticationSessionID != b {
					t.Fatalf("list = %v, %v; want only %s", got.rows, got.err, b)
				}
			}
		})
	}
}

// The caller uses this only after its sole actor has entered shutdown.
// Snapshot then returns ErrAuthenticationSessionClosed before consulting Done.
type retirementWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *retirementWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}
