package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"sidravia/internal/connection/environment"
	app "sidravia/internal/daemon/internal/application"
	host "sidravia/internal/daemon/internal/endpoint"
)

func TestRuntimeLifecycleHostReturnsNilAfterOrderedSnapshotDelivery(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())

	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	waitForSignal(t, observer.started, "observer start")
	waitForSignal(t, sink.started, "snapshot delivery")
	hostRunner.signalDone(nil)

	if err := waitForRuntimeResult(t, result); err != nil {
		t.Fatalf("run() error = %v, want nil on normal host shutdown", err)
	}
	waitForSignal(t, hostRunner.finished, "host completion")
	waitForSignal(t, observer.done, "observer completion")
	waitForSignal(t, sink.done, "delivery completion")
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleHostFailureCancelsOthers(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
	hostErr := errors.New("host failure sentinel")
	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	waitForSignal(t, observer.started, "observer start")
	waitForSignal(t, sink.started, "snapshot delivery")
	hostRunner.signalDone(hostErr)

	err := waitForRuntimeResult(t, result)
	if !errors.Is(err, hostErr) {
		t.Fatalf("run() error = %v, want host sentinel in error chain", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleObserverFailurePreservesCause(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
	observerErr := errors.New("observer failure sentinel")
	observer.block = false
	observer.err = observerErr
	observer.afterPublish = sink.started

	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	err := waitForRuntimeResult(t, result)
	if !errors.Is(err, observerErr) {
		t.Fatalf("run() error = %v, want observer sentinel in error chain", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleObserverNilWhileActiveFails(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
	observer.block = false
	observer.afterPublish = sink.started

	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	err := waitForRuntimeResult(t, result)
	if err == nil {
		t.Fatal("run() expected error when observer stopped while context remained active")
	}
	if !strings.Contains(err.Error(), "observer stopped unexpectedly") {
		t.Fatalf("run() error = %q, want unexpected observer stop", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleInvalidCallerContextsStartNothingAndShutDown(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, test := range []struct {
		name      string
		ctx       context.Context
		wantError bool
	}{
		{name: "nil", ctx: nil, wantError: true},
		{name: "already canceled", ctx: canceledCtx},
	} {
		t.Run(test.name, func(t *testing.T) {
			observer := newFakeObserver()
			hostRunner := newFakeHostRunner()
			sink := newFakeSnapshotSink()
			shutdown := &fakeShutdown{}
			rt := newLifecycleRuntime(observer, hostRunner, sink, shutdown, discardLogger())

			err := rt.run(test.ctx)
			if test.wantError && err == nil {
				t.Fatal("run() expected a nil-context error")
			}
			if !test.wantError && err != nil {
				t.Fatalf("run() error = %v, want nil", err)
			}
			assertSignalOpen(t, hostRunner.started, "host")
			assertSignalOpen(t, observer.started, "observer")
			assertSignalOpen(t, sink.started, "snapshot delivery")
			assertShutdown(t, shutdown)
		})
	}
}

func TestRuntimeLifecycleExternalCancellationIsAlwaysNormal(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
	observer.returnContextError = true
	published := make(chan struct{})
	rt.hostCfg.OnReady = func() { close(published) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := runRuntime(rt, ctx)
	waitForSignal(t, hostRunner.started, "host start")
	waitForSignal(t, published, "process readiness callback")
	waitForSignal(t, observer.started, "observer start")
	waitForSignal(t, sink.started, "snapshot delivery")
	cancel()

	if err := waitForRuntimeResult(t, result); err != nil {
		t.Fatalf("run() error = %v, want nil after external cancellation", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleExternalCancellationPreservesNonCancellationFailure(t *testing.T) {
	rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
	observerErr := errors.New("observer failure concurrent with caller cancellation")
	observer.err = observerErr
	ctx, cancel := context.WithCancel(context.Background())

	result := runRuntime(rt, ctx)
	waitForSignal(t, hostRunner.started, "host start")
	waitForSignal(t, observer.started, "observer start")
	waitForSignal(t, sink.started, "snapshot delivery")
	cancel()

	err := waitForRuntimeResult(t, result)
	if !errors.Is(err, observerErr) {
		t.Errorf("run() error = %v, want concurrent observer sentinel in error chain", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleSnapshotDeliveryFailurePreservesCause(t *testing.T) {
	observer := newFakeObserver()
	hostRunner := newFakeHostRunner()
	sink := newFakeSnapshotSink()
	deliveryErr := errors.New("snapshot delivery failure sentinel")
	sink.err = deliveryErr
	observer.addSnapshot(environment.NewSnapshot(1, time.Unix(100, 0), nil))
	shutdown := &fakeShutdown{
		activityDone: []<-chan struct{}{hostRunner.finished, observer.done, sink.done},
	}
	rt := newLifecycleRuntime(observer, hostRunner, sink, shutdown, discardLogger())

	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	err := waitForRuntimeResult(t, result)
	if !errors.Is(err, deliveryErr) {
		t.Fatalf("run() error = %v, want delivery sentinel in error chain", err)
	}
	assertShutdown(t, shutdown)
}

func TestRuntimeLifecycleShutdownCloseErrorIsReturnedAndJoined(t *testing.T) {
	closeErr := errors.New("shutdown close failure sentinel")

	t.Run("normal trigger", func(t *testing.T) {
		rt, _, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
		shutdown.closeErr = closeErr
		result := runRuntime(rt, context.Background())
		waitForSignal(t, hostRunner.started, "host start")
		waitForSignal(t, sink.started, "snapshot delivery")
		hostRunner.signalDone(nil)

		err := waitForRuntimeResult(t, result)
		if !errors.Is(err, closeErr) {
			t.Fatalf("run() error = %v, want close sentinel", err)
		}
		assertShutdown(t, shutdown)
	})

	t.Run("fatal trigger", func(t *testing.T) {
		rt, observer, hostRunner, sink, shutdown := newCoordinatedLifecycle(t, discardLogger())
		observerErr := errors.New("observer failure joined with close")
		observer.block = false
		observer.err = observerErr
		observer.afterPublish = sink.started
		shutdown.closeErr = closeErr
		result := runRuntime(rt, context.Background())
		waitForSignal(t, hostRunner.started, "host start")

		err := waitForRuntimeResult(t, result)
		if !errors.Is(err, observerErr) || !errors.Is(err, closeErr) {
			t.Fatalf("run() error = %v, want observer and close sentinels", err)
		}
		assertShutdown(t, shutdown)
	})
}

func TestRuntimeLifecycleJoinsIPCShutdownFailure(t *testing.T) {
	rt, _, hostRunner, _, _ := newCoordinatedLifecycle(t, discardLogger())
	hostErr := errors.New("host failure sentinel")
	ipcErr := errors.New("ipc shutdown failure sentinel")
	ipc := &fakeIPCShutdown{err: ipcErr, called: make(chan struct{}), started: make(chan struct{})}
	rt.ipcShutdown = ipc

	result := runRuntime(rt, context.Background())
	waitForSignal(t, hostRunner.started, "host start")
	hostRunner.signalDone(hostErr)
	waitForSignal(t, ipc.started, "IPC shutdown start")
	err := waitForRuntimeResult(t, result)
	if !errors.Is(err, hostErr) || !errors.Is(err, ipcErr) {
		t.Fatalf("run() error = %v, want host and IPC shutdown sentinels", err)
	}
	waitForSignal(t, ipc.called, "IPC shutdown completion")
}

func TestRuntimeReportsIPCPublicationFailureAndRecoveryWithoutPrivateDetails(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux secure runtime-info publication fixture")
	}
	var logs bytes.Buffer
	logger := newDaemonLogger(&logs, slog.LevelDebug)
	fixture := composeRuntimeWithJLUProfile(t, logger)
	fixture.runtime.hostRunner = host.Run
	const tokenMarker = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fixture.runtime.hostCfg.Token = tokenMarker
	runtimeInfo := fixture.paths.runtimeInfo
	if err := os.Mkdir(runtimeInfo, 0700); err != nil {
		t.Fatal(err)
	}
	if code := runMainWith(context.Background(), logger, func(context.Context, *slog.Logger) (runtimeLike, error) {
		return fixture.runtime, nil
	}); code != 1 {
		t.Fatalf("failed publication exit = %d", code)
	}
	failed := logs.String()
	if strings.Count(failed, "event=daemon_runtime_failed") != 1 ||
		!strings.Contains(failed, "phase=ipc_publish reason_code=operation_failed") ||
		strings.Contains(failed, "event=daemon_runtime_stopped") {
		t.Fatalf("unexpected failed publication events: %s", failed)
	}
	if err := os.Remove(runtimeInfo); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	retry := composeRuntimeWithJLUProfile(t, logger).runtime
	retry.hostRunner = host.Run
	retry.hostCfg.RuntimeInfoPath = runtimeInfo
	retry.hostCfg.Token = tokenMarker
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := runRuntime(retry, ctx)
	for {
		if _, err := os.Stat(runtimeInfo); err == nil {
			retry.stopCh <- struct{}{}
			break
		}
		if ctx.Err() != nil {
			t.Fatal("runtime publication did not recover")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := waitForRuntimeResult(t, done); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runtimeInfo); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime file survived shutdown: %v", err)
	}
	finished := logs.String()
	if !strings.Contains(finished, "event=daemon_runtime_stopped ipc_published=true") {
		t.Fatalf("unexpected recovered publication events: %s", finished)
	}
	for _, marker := range []string{runtimeInfo, tokenMarker, "127.0.0.1", "host: write runtime info"} {
		if strings.Contains(failed, marker) || strings.Contains(finished, marker) {
			t.Fatal("private endpoint detail appeared in runtime events")
		}
	}
}

type blockedTerminalLog struct {
	entered chan struct{}
	release chan struct{}
}

func (w blockedTerminalLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("event=daemon_runtime_stopped ipc_published=true automatic_login_wait_reason=credential_locked automatic_login_credential_outcome=abandoned automatic_login_end_reason=canceled")) {
		close(w.entered)
		<-w.release
	}
	return len(p), nil
}

type waitingCredentialPerformer struct {
	fakeAutomaticLoginPerformer
	waiting  chan struct{}
	returned chan struct{}
}

func (p waitingCredentialPerformer) PerformAutomaticLogin(ctx context.Context, observe func(app.AutomaticLoginCredentialEvent)) error {
	defer close(p.returned)
	observe(app.AutomaticLoginCredentialEvent{Phase: "waiting", ReasonCode: "credential_locked"})
	close(p.waiting)
	<-ctx.Done()
	observe(app.AutomaticLoginCredentialEvent{Phase: "abandoned", ReasonCode: "canceled"})
	return nil
}

func TestRuntimeClosesIPCAndWalletWaitBeforeWritingTerminalLog(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux secure runtime-info publication fixture")
	}
	output := blockedTerminalLog{entered: make(chan struct{}), release: make(chan struct{})}
	fixture := composeRuntimeWithJLUProfile(t, newDaemonLogger(output, slog.LevelDebug))
	rt := fixture.runtime
	rt.hostRunner = host.Run
	rt.hostCfg.Token = strings.Repeat("b", 64)
	rt.hostCfg.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	wallet := waitingCredentialPerformer{waiting: make(chan struct{}), returned: make(chan struct{})}
	rt.startup = wallet
	fixture.observer.addSnapshot(environment.NewSnapshot(1, time.Unix(100, 0), nil))
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	done := runRuntime(rt, ctx)
	defer func() {
		close(output.release)
		cancel()
		if err := waitForRuntimeResult(t, done); err != nil {
			t.Error(err)
		}
	}()
	var wire []byte
	for {
		var err error
		wire, err = os.ReadFile(fixture.paths.runtimeInfo)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || ctx.Err() != nil {
			t.Fatalf("read runtime info: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	var info struct{ Endpoint string }
	if err := json.Unmarshal(wire, &info); err != nil || !strings.HasPrefix(info.Endpoint, "ws://127.0.0.1:") {
		t.Fatal("invalid local test endpoint")
	}
	client := http.Client{Timeout: time.Second}
	response, err := client.Get("http" + strings.TrimPrefix(info.Endpoint, "ws"))
	if err != nil {
		t.Fatalf("IPC probe did not reach the published endpoint: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("IPC probe returned %d", response.StatusCode)
	}
	waitForSignal(t, wallet.waiting, "wallet waiting")
	cancel()
	waitForSignal(t, output.entered, "blocked terminal log")
	waitForSignal(t, wallet.returned, "wallet worker exit")
	if _, err := os.Stat(fixture.paths.runtimeInfo); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime info still exists before terminal log completes: %v", err)
	}
	if _, err := client.Get("http" + strings.TrimPrefix(info.Endpoint, "ws")); err == nil {
		t.Fatal("endpoint still serving before terminal log completes")
	}
}
