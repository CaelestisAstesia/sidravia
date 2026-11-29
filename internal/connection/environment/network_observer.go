package environment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
)

// Observer publishes network Snapshots until the caller's context is canceled.
type Observer interface {
	Observe(context.Context, chan<- Snapshot) error
}

// NewSystemObserver returns the production network Observer for the current
// platform. Linux reconciles on system notifications and while those are
// unavailable. Windows periodically reconciles. Other platforms are unsupported.
func NewSystemObserver(logger *slog.Logger) Observer {
	if logger == nil {
		logger = slog.Default()
	}
	return newSystemObserver(logger)
}

type networkCollector func() ([]NetworkInterface, error)
type nowClock func() time.Time

const (
	networkChangeWindow = 25 * time.Millisecond
	networkPollFallback = 2 * time.Second
)

type systemObserver struct {
	collect       networkCollector
	now           nowClock
	interval      time.Duration
	notifications []openNetworkNotifications
	logger        *slog.Logger
}

func (observer *systemObserver) Observe(ctx context.Context, output chan<- Snapshot) (result error) {
	if ctx == nil {
		return errors.New("network observer: nil context")
	}
	if output == nil {
		return errors.New("network observer: nil output channel")
	}
	if ctx.Err() != nil {
		return nil
	}

	var notifications networkNotifications
	if len(observer.notifications) != 0 {
		notifications = watchNetworkNotifications(ctx, observer.logger, observer.notifications)
		defer func() {
			if err := notifications.stop(); err != nil {
				result = errors.Join(result, err)
			}
		}()
	}

	var reconcile *time.Ticker
	var reconcileTick <-chan time.Time
	var currentInterval time.Duration
	defer func() {
		if reconcile != nil {
			reconcile.Stop()
		}
	}()
	updateReconciliation := func() {
		interval := observer.interval
		if notifications.degraded != nil && notifications.degraded() &&
			(interval == 0 || interval > networkPollFallback) {
			interval = networkPollFallback
		}
		if interval == currentInterval {
			return
		}
		currentInterval = interval
		if reconcile != nil {
			reconcile.Stop()
			reconcileTick = nil
		}
		if interval != 0 {
			reconcile = time.NewTicker(interval)
			reconcileTick = reconcile.C
		}
	}

	var lastFacts []NetworkInterface
	var revision uint64
	var window *time.Timer
	defer func() {
		if window != nil {
			window.Stop()
		}
	}()

	for {
		if ctx.Err() != nil {
			return nil
		}
		updateReconciliation()
		interfaces, err := observer.collect()
		if err != nil {
			return fmt.Errorf("network observer: collect network facts: %w", err)
		}
		if revision == 0 || !networkFactsEqual(lastFacts, interfaces) {
			lastFacts = interfaces
			revision++
			if observer.publish(ctx, output, revision, interfaces) {
				return nil
			}
		}

		// The first event starts a fixed window. Further events never extend
		// it, so a steady stream cannot indefinitely postpone collection.
		select {
		case <-ctx.Done():
			return nil
		case <-reconcileTick:
		case <-notifications.changed:
			if window == nil {
				window = time.NewTimer(networkChangeWindow)
			} else {
				window.Reset(networkChangeWindow)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-window.C:
			}
			// Anything signaled before collection is covered by the upcoming
			// read. Changes during collection stay queued for the next read.
			select {
			case <-notifications.changed:
			default:
			}
		}
	}
}

// publish constructs a Snapshot at the collection completion time and sends it.
// It returns true when the context was canceled while waiting for a blocked
// send, so the caller can return nil without inventing a partial result.
func (observer *systemObserver) publish(
	ctx context.Context,
	output chan<- Snapshot,
	revision uint64,
	interfaces []NetworkInterface,
) bool {
	snapshot := NewSnapshot(revision, observer.now(), interfaces)
	select {
	case output <- snapshot:
		return false
	case <-ctx.Done():
		return true
	}
}

func networkFactsEqual(a, b []NetworkInterface) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if !interfaceFactsEqual(a[index], b[index]) {
			return false
		}
	}
	return true
}

// interfaceFactsEqual compares the normalized network facts of two interfaces
// without considering Snapshot-level Revision or ObservedAt, so unchanged
// adapter facts cannot create a new revision merely because linked-list
// enumeration order changed.
func interfaceFactsEqual(a, b NetworkInterface) bool {
	if a.InterfaceID != b.InterfaceID ||
		a.DisplayName != b.DisplayName ||
		a.Description != b.Description ||
		a.OperationalState != b.OperationalState ||
		a.PhysicalMedium != b.PhysicalMedium ||
		a.HardwareBacked != b.HardwareBacked ||
		a.PhysicalConnectorPresent != b.PhysicalConnectorPresent ||
		a.FilterInterface != b.FilterInterface ||
		a.EndpointInterface != b.EndpointInterface ||
		a.AddressAssignmentMethod != b.AddressAssignmentMethod {
		return false
	}
	if !bytes.Equal(a.HardwareAddress(), b.HardwareAddress()) {
		return false
	}
	if !slices.Equal(a.IPv4AddressAssignments(), b.IPv4AddressAssignments()) {
		return false
	}
	if !slices.Equal(a.DefaultIPv4GatewayAddresses(), b.DefaultIPv4GatewayAddresses()) {
		return false
	}
	if !slices.Equal(a.DNSServerAddresses(), b.DNSServerAddresses()) {
		return false
	}
	leftDHCP, leftHas := a.DHCPServerIPv4Address()
	rightDHCP, rightHas := b.DHCPServerIPv4Address()
	if leftHas != rightHas {
		return false
	}
	return !leftHas || leftDHCP == rightDHCP
}
