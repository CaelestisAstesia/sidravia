// Package winservice adapts the lifetime of a single-process Windows service
// to a cancellable workload.
package winservice

import (
	"context"
	"errors"
	"sync"

	"golang.org/x/sys/windows/svc"
)

const (
	serviceFailureExitCode = 1
	pendingWaitMillis      = 15_000
)

var (
	errDispatcherExited = errors.New("Windows service dispatcher exited")
	errWorkloadExited   = errors.New("Windows service workload exited before stop")
)

// Run hands this process to the Service Control Manager. The workload calls
// ready when it can accept requests and returns nil after a clean shutdown.
// This function is the process entry point and must be called only once.
func Run(name string, workload func(ctx context.Context, ready func()) error) error {
	ctx, cancel := context.WithCancel(context.Background())
	handler := &serviceHandler{
		dispatch: ctx,
		started:  make(chan struct{}),
		result:   make(chan error, 1),
		workload: workload,
	}
	dispatchErr := svc.Run(name, handler)
	cancel()
	select {
	case <-handler.started:
		return errors.Join(dispatchErr, <-handler.result)
	default:
		if dispatchErr != nil {
			return dispatchErr
		}
		return errDispatcherExited
	}
}

type serviceHandler struct {
	dispatch context.Context
	started  chan struct{}
	result   chan error
	workload func(context.Context, func()) error
}

func (h *serviceHandler) Execute(_ []string, controls <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	close(h.started)
	err := h.serve(controls, statuses)
	h.result <- err
	if err != nil {
		return true, serviceFailureExitCode
	}
	return false, 0
}

func (h *serviceHandler) serve(controls <-chan svc.ChangeRequest, statuses chan<- svc.Status) error {
	status := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: pendingWaitMillis}
	if !publishStatus(h.dispatch, statuses, status) {
		return errDispatcherExited
	}

	ctx, cancel := context.WithCancel(h.dispatch)
	defer cancel()
	workerReady := make(chan struct{})
	ready := (<-chan struct{})(workerReady)
	finished := make(chan error, 1)
	var readyOnce sync.Once
	go func() {
		finished <- h.workload(ctx, func() { readyOnce.Do(func() { close(workerReady) }) })
	}()

	for {
		select {
		case result := <-finished:
			if h.dispatch.Err() != nil {
				return errors.Join(errDispatcherExited, result)
			}
			if result == nil && status.State != svc.StopPending {
				return errWorkloadExited
			}
			return result
		case <-ready:
			ready = nil
			if status.State != svc.StartPending {
				continue
			}
			status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
		case request, ok := <-controls:
			if !ok {
				cancel()
				return errors.Join(errDispatcherExited, <-finished)
			}
			switch request.Cmd {
			case svc.Interrogate:
			case svc.Stop, svc.Shutdown:
				if status.State == svc.StopPending {
					continue
				}
				status = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: pendingWaitMillis}
				cancel()
			default:
				continue
			}
		case <-h.dispatch.Done():
			return errors.Join(errDispatcherExited, <-finished)
		}
		if !publishStatus(h.dispatch, statuses, status) {
			return errors.Join(errDispatcherExited, <-finished)
		}
	}
}

func publishStatus(ctx context.Context, statuses chan<- svc.Status, status svc.Status) bool {
	select {
	case statuses <- status:
		return true
	case <-ctx.Done():
		return false
	}
}
