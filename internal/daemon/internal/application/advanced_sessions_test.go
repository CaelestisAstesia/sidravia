package application

import (
	"context"
	"errors"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/daemon/internal/supervisor"
	"sidravia/internal/ipc/contract"
)

func TestAdvancedConfigurationIPCContinuesAfterDisconnectUntilDaemonStops(t *testing.T) {
	for _, daemonStops := range []bool{false, true} {
		name := "disconnect"
		if daemonStops {
			name = "daemon stops"
		}
		t.Run(name, func(t *testing.T) {
			setup := newApplicationTestSetup(t)
			defer setup.cleanup()
			app := setup.application
			app.multiSession = true
			options := launchcontract.Headless()
			options.SessionMode = contract.SessionMulti
			dispatcher := newIPCDispatcher(app, "test", "build", options, nil)
			defer dispatcher.close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			_, release, err := app.lockTarget(ctx, "configuration-1", "", manageTarget)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if release != nil {
					release()
				}
			}()
			clientCtx, disconnect := context.WithCancel(ctx)
			defer disconnect()
			result := make(chan *contract.Error, 1)
			go func() {
				_, failure := dispatcher.handle(clientCtx, contract.MethodSessionStartConfiguration, []byte(`{"configurationId":"configuration-1"}`))
				result <- failure
			}()
			for {
				app.targetMu.Lock()
				queued := len(app.operations["configuration-1"]) == 2
				app.targetMu.Unlock()
				if queued {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("start did not enter the target queue")
				case <-time.After(time.Millisecond):
				}
			}
			disconnect()
			if daemonStops {
				dispatcher.cancelMemberOperations()
			} else {
				release()
				release = nil
			}
			select {
			case failure := <-result:
				if (failure != nil) != daemonStops {
					t.Fatalf("start error = %+v, daemon stops = %v", failure, daemonStops)
				}
			case <-ctx.Done():
				t.Fatal("start did not complete")
			}
		})
	}
}

// Hold the credential-access gate for A and queue another A before down.
// B must start while A is held, and neither old start may survive down.
func TestAdvancedStopCancelsEarlierStartsOnlyOnItsConfiguration(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	app := setup.application
	app.multiSession = true
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := app.catalog.Create(ctx, appTestConfiguration("other"), "fictional", false); err != nil {
		t.Fatal(err)
	}
	first, release, err := app.lockTarget(ctx, "configuration-1", "", startTarget)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	second := make(chan error, 1)
	go func() { _, err := app.StartConfigurationAuthentication(ctx, "configuration-1"); second <- err }()
	for {
		app.targetMu.Lock()
		n := len(app.operations["configuration-1"])
		app.targetMu.Unlock()
		if n == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("second start did not queue")
		case <-time.After(time.Millisecond):
		}
	}
	result, err := app.StartConfigurationAuthentication(ctx, "other")
	if err != nil || result.Outcome != SessionStartCreated {
		t.Fatalf("independent start: %v %s", err, result.Outcome)
	}
	stopped := make(chan error, 1)
	go func() { _, err := app.stopConfiguration(ctx, "configuration-1"); stopped <- err }()
	select {
	case <-first.Done():
	case <-ctx.Done():
		t.Fatal("down did not cancel the active lookup")
	}
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued start: %v", err)
	}
	release()
	release = nil
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := app.configurationSession(ctx, "configuration-1"); !errors.Is(err, supervisor.ErrSessionNotFound) {
		t.Fatalf("A revived: %v", err)
	}
	if got, err := app.configurationSession(ctx, "other"); err != nil || got.AuthenticationSessionID != result.SessionID {
		t.Fatalf("B changed: %v", err)
	}
}
