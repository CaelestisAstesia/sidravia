package environment

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"
)

// A native source retains an invalidation without blocking the system's
// callback. A setup failure may also return a stop function for partial setup.
type networkChanges struct {
	changed      <-chan struct{}
	failed       <-chan error
	disconnected <-chan struct{}
	stop         func() error
}

type openNetworkNotifications func(context.Context) (networkChanges, error)

// networkNotifications is the view of the sources used by the snapshot loop.
type networkNotifications struct {
	changed  <-chan struct{}
	degraded func() bool
	stop     func() error
}

const (
	networkRetryInitial = 250 * time.Millisecond
	networkRetryMaximum = 5 * time.Second
)

func watchNetworkNotifications(ctx context.Context, logger *slog.Logger, openers []openNetworkNotifications) networkNotifications {
	ctx, cancel := context.WithCancel(ctx)
	changed := make(chan struct{}, 1)
	started := make(chan struct{}, len(openers))
	finished := make(chan error, len(openers))
	var active atomic.Int32
	for _, open := range openers {
		go func() {
			finished <- watchNetworkNotificationSource(ctx, logger, open, &active, started, changed)
		}()
	}
	for range openers {
		<-started
	}
	return networkNotifications{
		changed:  changed,
		degraded: func() bool { return int(active.Load()) != len(openers) },
		stop: func() error {
			cancel()
			var result error
			for range openers {
				if err := <-finished; err != nil {
					result = errors.Join(result, err)
				}
			}
			return result
		},
	}
}

func watchNetworkNotificationSource(ctx context.Context, logger *slog.Logger, open openNetworkNotifications,
	active *atomic.Int32, started, changed chan<- struct{},
) error {
	first := true
	outage := false
	delay := networkRetryInitial
	for {
		source, err := open(ctx)
		if err == nil {
			active.Add(1)
		}
		if first {
			started <- struct{}{}
			first = false
		} else if err == nil {
			// Subscription is live before repairing facts that could have
			// changed while the source was unavailable.
			signalNetworkChange(changed)
		}
		if err == nil {
			outage = false
			delay = networkRetryInitial
			err = forwardNetworkNotifications(ctx, source, changed)
			active.Add(-1)
		}
		if err != nil && ctx.Err() == nil && !outage {
			logger.Warn("网络变化通知暂不可用，正在轮询并重试",
				"event", "network_observer.notifications_unavailable", "error", err)
			outage = true
			signalNetworkChange(changed)
		}
		if source.stop != nil {
			if closeErr := source.stop(); closeErr != nil {
				// Avoid reopening a source whose system resources may still
				// be owned. The observer remains in degraded mode.
				logger.Warn("网络变化通知清理失败",
					"event", "network_observer.notifications_cleanup_failed", "error", closeErr)
				return errors.Join(err, closeErr)
			}
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
			if ctx.Err() != nil {
				return nil
			}
		}
		delay = min(delay*2, networkRetryMaximum)
	}
}

func forwardNetworkNotifications(ctx context.Context, source networkChanges, changed chan<- struct{}) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-source.failed:
			return err
		case <-source.disconnected:
			return errors.New("network notification connection closed")
		case <-source.changed:
			signalNetworkChange(changed)
		}
	}
}

func signalNetworkChange(changed chan<- struct{}) {
	select {
	case changed <- struct{}{}:
	default:
	}
}
