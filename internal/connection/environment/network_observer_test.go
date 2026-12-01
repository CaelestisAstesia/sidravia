package environment

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSystemObserverPublishesFirstCollectionImmediatelyAsRevisionOne(t *testing.T) {
	calls := 0
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			calls++
			return cloneInterfaces([]NetworkInterface{testInterface("eth0")}), nil
		},
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	output := make(chan Snapshot, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()

	select {
	case snapshot := <-output:
		if snapshot.Revision != 1 {
			t.Fatalf("expected revision 1, got %d", snapshot.Revision)
		}
		if snapshot.ObservedAt != time.Unix(100, 0) {
			t.Fatalf("expected observed at unix 100, got %v", snapshot.ObservedAt)
		}
		if got := len(snapshot.Interfaces()); got != 1 {
			t.Fatalf("expected 1 interface, got %d", got)
		}
	case <-time.After(time.Second):
		t.Fatal("first collection was not published immediately")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("unexpected error after cancellation: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 collection before cancellation, got %d", calls)
	}
}

func TestSystemObserverSuppressesEquivalentAndPublishesRevisionTwo(t *testing.T) {
	base := testInterface("eth0")
	changed := testInterfaceWithGateway("eth0", netip.MustParseAddr("192.168.1.1"))

	calls := 0
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			calls++
			switch calls {
			case 1:
				return cloneInterfaces([]NetworkInterface{base}), nil
			case 2:
				return cloneInterfaces([]NetworkInterface{base}), nil
			default:
				return cloneInterfaces([]NetworkInterface{changed}), nil
			}
		},
		now:      stepClock(time.Unix(100, 0)),
		interval: 5 * time.Millisecond,
	}
	output := make(chan Snapshot, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()

	first := receiveSnapshot(t, output)
	if first.Revision != 1 {
		t.Fatalf("expected first revision 1, got %d", first.Revision)
	}
	if first.ObservedAt != time.Unix(101, 0) {
		t.Fatalf("expected first observed at unix 101, got %v", first.ObservedAt)
	}

	second := receiveSnapshot(t, output)
	if second.Revision != 2 {
		t.Fatalf("expected second revision 2, got %d", second.Revision)
	}
	if second.ObservedAt != time.Unix(102, 0) {
		t.Fatalf("expected second observed at unix 102, got %v", second.ObservedAt)
	}
	if calls < 3 {
		t.Fatalf("expected at least 3 collections, got %d", calls)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("unexpected error after cancellation: %v", err)
	}
}

func TestInterfaceFactsEqualDetectsClassificationChanges(t *testing.T) {
	base := testInterface("eth0")
	tests := []struct {
		name   string
		mutate func(*NetworkInterface)
	}{
		{
			name: "hardware",
			mutate: func(networkInterface *NetworkInterface) {
				networkInterface.HardwareBacked = !networkInterface.HardwareBacked
			},
		},
		{
			name: "connector",
			mutate: func(networkInterface *NetworkInterface) {
				networkInterface.PhysicalConnectorPresent = !networkInterface.PhysicalConnectorPresent
			},
		},
		{
			name: "filter",
			mutate: func(networkInterface *NetworkInterface) {
				networkInterface.FilterInterface = !networkInterface.FilterInterface
			},
		},
		{
			name: "endpoint",
			mutate: func(networkInterface *NetworkInterface) {
				networkInterface.EndpointInterface = !networkInterface.EndpointInterface
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := base.clone()
			test.mutate(&changed)
			if interfaceFactsEqual(base, changed) {
				t.Fatal("interfaces with different classification facts are equal")
			}
		})
	}
}

func TestSystemObserverSnapshotIsolatedFromCallerMutation(t *testing.T) {
	source := []NetworkInterface{testInterface("eth0")}
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			return cloneInterfaces(source), nil
		},
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	output := make(chan Snapshot, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()

	snapshot := receiveSnapshot(t, output)

	// Mutate the source slice and the slice returned by the snapshot.
	source[0] = testInterface("changed")
	returnedInterfaces := snapshot.Interfaces()
	returnedInterfaces[0] = testInterface("mutated")

	cancel()
	<-done

	if got := string(snapshot.Interfaces()[0].InterfaceID); got != "eth0" {
		t.Fatalf("published snapshot was mutated through source or returned slice: %q", got)
	}
}

func TestSystemObserverBlockedSendExitsAfterCancellation(t *testing.T) {
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			return cloneInterfaces([]NetworkInterface{testInterface("eth0")}), nil
		},
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	output := make(chan Snapshot) // unbuffered, no receiver
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	before := runtime.NumGoroutine()
	go func() { done <- observer.Observe(ctx, output) }()

	// Let Observe collect and block on the unbuffered send.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected nil after cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked send did not exit after cancellation")
	}

	// Observe must not leave a helper goroutine behind.
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("observer left goroutines behind: before=%d after=%d", before, after)
	}
}

func TestSystemObserverCancellationDuringTimerWaitReturnsNil(t *testing.T) {
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			return cloneInterfaces([]NetworkInterface{testInterface("eth0")}), nil
		},
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	output := make(chan Snapshot, 1)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()

	// First collection publishes immediately; Observe then waits on the
	// hour-long ticker.
	receiveSnapshot(t, output)
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected nil during timer wait, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timer wait did not exit after cancellation")
	}
}

func TestSystemObserverCollectorErrorPreservesCause(t *testing.T) {
	sentinel := errors.New("collect failed")
	observer := &systemObserver{
		collect: func() ([]NetworkInterface, error) {
			return nil, sentinel
		},
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	output := make(chan Snapshot, 1)

	err := observer.Observe(context.Background(), output)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected error to wrap sentinel cause, got %v", err)
	}
	select {
	case snapshot := <-output:
		t.Fatalf("collector error published a snapshot: %+v", snapshot)
	default:
	}
}

func TestSystemObserverRejectsNilContextAndOutput(t *testing.T) {
	observer := &systemObserver{
		collect:  func() ([]NetworkInterface, error) { return nil, nil },
		now:      fixedClock(time.Unix(100, 0)),
		interval: time.Hour,
	}
	if err := observer.Observe(nil, make(chan Snapshot, 1)); err == nil {
		t.Fatal("expected error for nil context")
	}
	if err := observer.Observe(context.Background(), nil); err == nil {
		t.Fatal("expected error for nil output channel")
	}
}

func testInterface(id string) NetworkInterface {
	ifc, err := NewNetworkInterface(NetworkInterfaceFacts{
		InterfaceID:      InterfaceID(id),
		DisplayName:      id,
		OperationalState: OperationalStateUp,
		PhysicalMedium:   PhysicalMediumWired,
		HardwareAddress:  []byte{0, 1, 2, 3, 4, 5},
	})
	if err != nil {
		panic(err)
	}
	return ifc
}

func testInterfaceWithGateway(id string, gateway netip.Addr) NetworkInterface {
	ifc, err := NewNetworkInterface(NetworkInterfaceFacts{
		InterfaceID:                 InterfaceID(id),
		DisplayName:                 id,
		OperationalState:            OperationalStateUp,
		PhysicalMedium:              PhysicalMediumWired,
		HardwareAddress:             []byte{0, 1, 2, 3, 4, 5},
		DefaultIPv4GatewayAddresses: []netip.Addr{gateway},
	})
	if err != nil {
		panic(err)
	}
	return ifc
}

func cloneInterfaces(interfaces []NetworkInterface) []NetworkInterface {
	cloned := make([]NetworkInterface, len(interfaces))
	for index, value := range interfaces {
		cloned[index] = value.clone()
	}
	return cloned
}

func fixedClock(moment time.Time) nowClock {
	return func() time.Time { return moment }
}

func stepClock(start time.Time) nowClock {
	var step int
	return func() time.Time {
		step++
		return start.Add(time.Duration(step) * time.Second)
	}
}

func receiveSnapshot(t *testing.T, output <-chan Snapshot) Snapshot {
	t.Helper()
	select {
	case snapshot := <-output:
		return snapshot
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for snapshot")
		return Snapshot{}
	}
}

func TestSystemObserverPublishesDescriptionChange(t *testing.T) {
	base, err := NewNetworkInterface(NetworkInterfaceFacts{InterfaceID: "eth0", DisplayName: "Ethernet", Description: "Device A"})
	if err != nil {
		t.Fatal(err)
	}
	changed := base
	changed.Description = "Device B"
	calls := 0
	observer := &systemObserver{collect: func() ([]NetworkInterface, error) {
		calls++
		if calls < 3 {
			return []NetworkInterface{base}, nil
		}
		return []NetworkInterface{changed}, nil
	}, now: stepClock(time.Unix(100, 0)), interval: 5 * time.Millisecond}
	output := make(chan Snapshot, 4)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()
	first := receiveSnapshot(t, output)
	second := receiveSnapshot(t, output)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 || second.Revision != 2 || second.Interfaces()[0].Description != "Device B" {
		t.Fatal("description-only change not published")
	}
	if first.Interfaces()[0].Description != "Device A" {
		t.Fatal("old immutable snapshot changed")
	}
}

func TestSystemObserverCollectsChangesArrivingDuringInitialRead(t *testing.T) {
	changed := make(chan struct{}, 1)
	stopped := false
	var subscribed bool
	calls := 0
	observer := &systemObserver{
		now:      time.Now,
		interval: time.Hour,
		notifications: []openNetworkNotifications{func(context.Context) (networkChanges, error) {
			subscribed = true
			return networkChanges{changed: changed, stop: func() error {
				stopped = true
				return nil
			}}, nil
		}},
		logger: slog.New(slog.DiscardHandler),
		collect: func() ([]NetworkInterface, error) {
			if !subscribed {
				return nil, errors.New("initial read preceded subscription")
			}
			calls++
			if calls == 1 {
				for range 100 {
					signalNetworkChange(changed)
				}
				return nil, nil
			}
			return []NetworkInterface{testInterface("eth0")}, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := make(chan Snapshot)
	done := make(chan error, 1)
	go func() { done <- observer.Observe(ctx, output) }()

	first := receiveSnapshot(t, output)
	second := receiveSnapshot(t, output)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 || second.Revision != 2 || !stopped || calls != 2 {
		t.Fatalf("revisions %d, %d, stopped %t, collections %d", first.Revision, second.Revision, stopped, calls)
	}
}

func TestSystemObserverPollsOnlyDuringNotificationOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := make(chan error, 1)
		linkChanges := make(chan struct{}, 1)
		var facts, collects, stops, attempts atomic.Int32
		var reconnect atomic.Bool
		observer := &systemObserver{
			now:    time.Now,
			logger: slog.New(slog.DiscardHandler),
			notifications: []openNetworkNotifications{
				func(context.Context) (networkChanges, error) {
					return networkChanges{changed: linkChanges}, nil
				},
				func(context.Context) (networkChanges, error) {
					stop := func() error { stops.Add(1); return nil }
					if attempts.Add(1) == 1 || reconnect.Load() {
						return networkChanges{failed: failed, stop: stop}, nil
					}
					return networkChanges{stop: stop}, errors.New("partial subscription")
				},
			},
			collect: func() ([]NetworkInterface, error) {
				collects.Add(1)
				switch facts.Load() {
				case 1:
					return []NetworkInterface{testInterface("eth0")}, nil
				case 2:
					return []NetworkInterface{testInterface("eth1")}, nil
				default:
					return nil, nil
				}
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		output := make(chan Snapshot)
		done := make(chan error, 1)
		go func() { done <- observer.Observe(ctx, output) }()

		first := receiveSnapshot(t, output)
		time.Sleep(time.Minute)
		if got := collects.Load(); got != 1 {
			t.Fatalf("healthy period: got %d collections, want only the initial collection", got)
		}
		failed <- errors.New("lost subscription")
		synctest.Wait()
		time.Sleep(2 * networkChangeWindow)
		facts.Store(1)
		signalNetworkChange(linkChanges)
		second := receiveSnapshot(t, output) // The other source kept running.
		facts.Store(2)
		select {
		case third := <-output:
			if third.Revision != 3 || third.Interfaces()[0].InterfaceID != "eth1" {
				t.Fatalf("degraded periodic snapshot = %+v", third)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("degraded period did not poll")
		}

		facts.Store(0)
		reconnect.Store(true)
		select {
		case recovered := <-output:
			if recovered.Revision != 4 || len(recovered.Interfaces()) != 0 {
				t.Fatalf("recovery snapshot = %+v", recovered)
			}
		case <-time.After(networkRetryMaximum + time.Second):
			t.Fatal("no reconciliation after reconnect")
		}
		time.Sleep(networkRetryMaximum + networkPollFallback)
		synctest.Wait()
		steady := collects.Load()
		time.Sleep(time.Minute)
		if got := collects.Load(); got != steady {
			t.Fatalf("polling continued after recovery: %d -> %d", steady, got)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if first.Revision != 1 || second.Revision != 2 || second.Interfaces()[0].InterfaceID != "eth0" ||
			stops.Load() != attempts.Load() || attempts.Load() < 3 {
			t.Fatalf("revisions %d/%d, subscriptions %d, stops %d",
				first.Revision, second.Revision, attempts.Load(), stops.Load())
		}
	})
}

func BenchmarkInterfaceFactsEqual(b *testing.B) {
	left := testInterfaceWithGateway("eth0", netip.MustParseAddr("192.0.2.1"))
	right := left.clone()
	b.ReportAllocs()
	for b.Loop() {
		if !interfaceFactsEqual(left, right) {
			b.Fatal("equivalent observations differ")
		}
	}
}
