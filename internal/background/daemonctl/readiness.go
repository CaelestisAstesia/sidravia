package daemonctl

import (
	"context"
	"errors"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/ipc/contract"
)

// IsReadinessUnconfirmed identifies the stable ambiguous-start error without
// exposing discovery paths or private implementation details.
func IsReadinessUnconfirmed(err error) bool {
	var timeout *daemonReadinessTimeoutError
	return errors.As(err, &timeout)
}

func matchesOptions(status *contract.StatusResult, options launchcontract.Options) bool {
	if status == nil || (status.SessionMode == contract.SessionMulti) != (options.SessionMode == contract.SessionMulti) {
		return false
	}
	if options.Mode == launchcontract.ModeDesktop && options.DesktopOwnerStart != "" {
		return MatchesDesktopOwner(status, options.DesktopOwnerPID, options.DesktopOwnerStart)
	}
	return MatchesMode(status, options.Mode, options.DesktopOwnerPID)
}

// MatchesMode confirms the reported mode and, for a desktop generation, its owner.
func MatchesMode(status *contract.StatusResult, mode launchcontract.Mode, owner int) bool {
	if status == nil || status.Mode != string(mode) {
		return false
	}
	if mode == launchcontract.ModeDesktop {
		return status.DesktopOwnerPID != nil && *status.DesktopOwnerPID == owner
	}
	return status.DesktopOwnerPID == nil
}

// MatchesDesktopOwner requires the daemon's verified owner generation, even
// when the PID has already been assigned to a new GUI.
func MatchesDesktopOwner(status *contract.StatusResult, pid int, start string) bool {
	return start != "" && MatchesMode(status, launchcontract.ModeDesktop, pid) &&
		status.DesktopOwnerStart == start
}

var errDaemonSingletonContention = errors.New("sidraviad singleton contention")

var errDaemonExitedBeforeReadiness = errors.New("sidraviad exited before readiness")

type daemonEarlyExitError struct{ cause error }

func (e *daemonEarlyExitError) Error() string {
	return "sidraviad 在就绪前退出；请检查当前模式的 daemon 日志（portable 包位于 logs\\sidraviad.log）"
}
func (e *daemonEarlyExitError) Unwrap() error { return e.cause }

type daemonReadinessTimeoutError struct{ cause error }

func (*daemonReadinessTimeoutError) Error() string {
	return "守护进程：启动结果尚未确认；sidraviad 可能仍在启动。请运行 sidraviactl daemon status 确认状态后再重试"
}
func (e *daemonReadinessTimeoutError) Unwrap() error {
	return errors.Join(context.DeadlineExceeded, e.cause)
}

func waitForReadiness(total, interval time.Duration, exited <-chan error, attempt func() (bool, error)) error {
	return waitForReadinessWithRelaunch(total, interval, exited, attempt, nil)
}

func waitForReadinessWithRelaunch(total, interval time.Duration, exited <-chan error, attempt func() (bool, error), relaunch func() (daemonLaunch, error)) error {
	return waitForReadinessInContext(context.Background(), total, interval, exited, attempt, relaunch)
}

func waitForReadinessInContext(parent context.Context, total, interval time.Duration, exited <-chan error, attempt func() (bool, error), relaunch func() (daemonLaunch, error)) error {
	ctx, cancel := context.WithTimeout(parent, total)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var contentionCause error
	relaunches := 0
	for {
		if err := parent.Err(); err != nil {
			return err
		}
		select {
		case waitErr := <-exited:
			ready, err := attempt()
			if err != nil {
				return err
			}
			if ready {
				return nil
			}
			if errors.Is(waitErr, errDaemonSingletonContention) {
				contentionCause = waitErr
				exited = nil // one observed exit must not become a closed-channel busy loop
				continue
			}
			if waitErr == nil {
				waitErr = errDaemonExitedBeforeReadiness
			}
			return &daemonEarlyExitError{cause: waitErr}
		case <-ctx.Done():
			if err := parent.Err(); err != nil {
				return err
			}
			ready, err := attempt()
			if err != nil {
				return err
			}
			if ready {
				return nil
			}
			return &daemonReadinessTimeoutError{cause: contentionCause}
		case <-ticker.C:
			ready, err := attempt()
			if err != nil {
				return err
			}
			if ready {
				return nil
			}
			if exited == nil && contentionCause != nil && relaunch != nil && relaunches < 2 && ctx.Err() == nil {
				child, err := relaunch()
				if err != nil {
					return wrapSafeOperation("启动 sidraviad", err)
				}
				if child.exited != nil {
					relaunches++
					exited = child.exited
				}
			}
		}
	}
}
