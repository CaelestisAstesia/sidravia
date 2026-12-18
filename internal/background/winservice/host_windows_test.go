package winservice

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestHostReportsReadyAndWaitsForCleanStop(t *testing.T) {
	for _, test := range []struct {
		name string
		cmd  svc.Cmd
	}{{"stop", svc.Stop}, {"shutdown", svc.Shutdown}} {
		t.Run(test.name, func(t *testing.T) {
			allowReady := make(chan struct{})
			canceled := make(chan struct{})
			release := make(chan struct{})
			controls, statuses, result := startTestHost(t, func(ctx context.Context, ready func()) error {
				select {
				case <-allowReady:
					ready()
				case <-ctx.Done():
					return ctx.Err()
				}
				<-ctx.Done()
				close(canceled)
				<-release
				return nil
			})
			t.Cleanup(func() { close(release) })

			if status := receive(t, statuses); status.State != svc.StartPending || status.Accepts != 0 {
				t.Fatalf("before readiness: %+v", status)
			}
			close(allowReady)
			running := receive(t, statuses)
			if running.State != svc.Running || running.Accepts != svc.AcceptStop|svc.AcceptShutdown {
				t.Fatalf("after readiness: %+v", running)
			}
			controls <- svc.ChangeRequest{Cmd: svc.Interrogate}
			if observed := receive(t, statuses); observed != running {
				t.Fatalf("interrogate returned %+v, want %+v", observed, running)
			}
			controls <- svc.ChangeRequest{Cmd: test.cmd}
			if status := receive(t, statuses); status.State != svc.StopPending || status.Accepts != 0 {
				t.Fatalf("stopping: %+v", status)
			}
			receive(t, canceled)
			select {
			case err := <-result:
				t.Fatalf("reported exit before workload cleanup: %v", err)
			default:
			}
			release <- struct{}{}
			if err := receive(t, result); err != nil {
				t.Fatalf("clean stop: %v", err)
			}
		})
	}
}

func TestHostReportsWorkloadFailure(t *testing.T) {
	sentinel := errors.New("startup failed")
	_, statuses, result := startTestHost(t, func(context.Context, func()) error { return sentinel })
	if status := receive(t, statuses); status.State != svc.StartPending {
		t.Fatalf("initial status: %+v", status)
	}
	if err := receive(t, result); !errors.Is(err, sentinel) {
		t.Fatalf("workload failure = %v, want %v", err, sentinel)
	}
}

func TestHostWaitsWhenDispatcherDisappears(t *testing.T) {
	cleanedUp := make(chan struct{})
	controls := make(chan svc.ChangeRequest)
	statuses := make(chan svc.Status)
	dispatch, stop := context.WithCancel(context.Background())
	defer stop()
	handler := serviceHandler{
		dispatch: dispatch,
		workload: func(ctx context.Context, ready func()) error {
			ready()
			<-ctx.Done()
			close(cleanedUp)
			return nil
		},
	}
	result := make(chan error, 1)
	go func() { result <- handler.serve(controls, statuses) }()
	receive(t, statuses)
	receive(t, statuses)
	stop()
	if err := receive(t, result); !errors.Is(err, errDispatcherExited) {
		t.Fatalf("dispatcher result = %v", err)
	}
	select {
	case <-cleanedUp:
	default:
		t.Fatal("host returned before workload cleanup")
	}
}

func startTestHost(t *testing.T, workload func(context.Context, func()) error) (chan<- svc.ChangeRequest, <-chan svc.Status, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	controls := make(chan svc.ChangeRequest, 1)
	statuses := make(chan svc.Status)
	result := make(chan error, 1)
	handler := serviceHandler{dispatch: ctx, workload: workload}
	go func() { result <- handler.serve(controls, statuses) }()
	return controls, statuses, result
}

func receive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case value := <-c:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for service lifecycle event")
		var zero T
		return zero
	}
}
