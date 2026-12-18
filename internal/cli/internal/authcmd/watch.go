package authcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
)

var errAuthWatchUnavailable = errors.New("daemon does not provide state watching")

type authWatchFailure struct {
	message string
	cause   error
}

func (failure *authWatchFailure) Error() string { return failure.message }
func (failure *authWatchFailure) Unwrap() error { return failure.cause }

func safeAuthWatchFailure(message string, cause error) error {
	if cause == nil {
		return nil
	}
	return &authWatchFailure{message: message, cause: cause}
}

func Watch(ctx context.Context, connectionDeps daemonconn.Connection, output, status io.Writer, observeIssues func(context.Context)) error {
	if output == nil {
		output = io.Discard
	}
	if status == nil {
		status = io.Discard
	}
	return watchAuth(ctx, connectionDeps, output, status, time.Second, observeIssues)
}

func watchAuth(ctx context.Context, deps daemonconn.Connection, output, status io.Writer, retryDelay time.Duration, observeIssues func(context.Context)) error {
	delay := retryDelay
	recovering := false
	for {
		if recovering {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return nil
			}
		}
		sub, retryable, err := subscribeAuthWatch(ctx, deps)
		if err != nil {
			if recovering && retryable {
				delay = min(2*delay, 30*time.Second)
				continue
			}
			return err
		}

		disconnected, err := sub.observe(ctx, output, status, recovering, observeIssues)
		if !disconnected || err != nil {
			return err
		}
		if err := writeAuthWatchBlock(status, "daemon 状态连接已断开，以上状态可能已过期，正在重连。\n"); err != nil {
			return safeAuthWatchFailure("写入 daemon 断线提示失败", err)
		}
		recovering = true
		delay = retryDelay
	}
}

type authWatchSubscription struct {
	connection daemonconn.Client
	stream     contract.StateEventStream
	bootstrap  contract.StateBootstrap
}

// A retryable error is only retried after the command has displayed a bootstrap.
func subscribeAuthWatch(ctx context.Context, connectionDeps daemonconn.Connection) (authWatchSubscription, bool, error) {
	var empty authWatchSubscription
	if connectionDeps.Acquire == nil {
		return empty, false, safeAuthWatchFailure("无法连接已有 daemon；请确认 daemon 已启动", errors.New("missing read-only acquisition"))
	}
	acquireCtx, cancelAcquire := context.WithTimeout(ctx, connectionDeps.Timeout)
	connection, err := connectionDeps.Acquire(acquireCtx)
	acquireContextErr := acquireCtx.Err()
	acquireCause := context.Cause(acquireCtx)
	cancelAcquire()
	if err != nil {
		cleanupErr := closeAuthWatchConnection(connection)
		retryable := cleanupErr == nil && !errors.Is(err, daemonctl.ErrIncompatibleGeneration) && !errors.Is(err, daemonctl.ErrModeConflict) && !errors.Is(err, daemonctl.ErrInstallationMismatch)
		cause := errors.Join(err, acquireContextErr, acquireCause, context.Cause(ctx))
		message := "无法连接已有 daemon；请确认 daemon 已启动"
		if errors.Is(err, daemonctl.ErrIncompatibleGeneration) {
			message = "当前 daemon 与此 CTL 版本不兼容；请使用同版本的 sidraviactl"
		} else if errors.Is(err, daemonctl.ErrInstallationMismatch) {
			message = daemonctl.ErrInstallationMismatch.Error()
		}
		return empty, retryable, errors.Join(safeAuthWatchFailure(message, cause), cleanupErr)
	}
	if connection == nil {
		return empty, true, safeAuthWatchFailure("无法连接已有 daemon；请确认 daemon 已启动", errors.New("daemon connection unavailable"))
	}

	source, ok := connection.(contract.StateEventSource)
	if !ok {
		return empty, false, errors.Join(safeAuthWatchFailure("当前 daemon 不支持实时状态监听", errAuthWatchUnavailable), closeAuthWatchConnection(connection))
	}

	ackCtx, cancelAck := context.WithTimeout(ctx, connectionDeps.Timeout)
	bootstrap, stream, subscribeErr := source.SubscribeStateEvents(ackCtx)
	ackContextErr := ackCtx.Err()
	ackCause := context.Cause(ackCtx)
	cancelAck()
	if subscribeErr != nil {
		cause := errors.Join(subscribeErr, ackContextErr, ackCause, context.Cause(ctx))
		var requestFailure *client.RequestFailure
		retryable := true
		if errors.As(subscribeErr, &requestFailure) {
			subscribeErr = safeAuthWatchFailure(terminal.IPCErrorText(requestFailure.Code), cause)
			retryable = requestFailure.Code == contract.ErrorCodeStateSnapshotUnavailable || requestFailure.Code == contract.ErrorCodeStateSnapshotTooLarge
		} else {
			subscribeErr = safeAuthWatchFailure("订阅 daemon 状态失败", cause)
		}
		cleanupErr := errors.Join(closeAuthWatchStream(stream), closeAuthWatchConnection(connection))
		return empty, retryable && cleanupErr == nil, errors.Join(subscribeErr, cleanupErr)
	}
	if stream == nil {
		return empty, false, errors.Join(
			safeAuthWatchFailure("daemon 状态监听不可用", errors.New("nil state event stream")),
			closeAuthWatchConnection(connection),
		)
	}

	return authWatchSubscription{connection: connection, stream: stream, bootstrap: bootstrap}, false, nil
}

func (sub authWatchSubscription) observe(ctx context.Context, output, status io.Writer, recovering bool, observeIssues func(context.Context)) (disconnected bool, err error) {
	var readErr error
	defer func() {
		cleanupErr := errors.Join(closeAuthWatchStream(sub.stream), closeAuthWatchConnection(sub.connection))
		if cleanupErr != nil {
			err = errors.Join(err, safeAuthWatchFailure("daemon 状态连接已断开", readErr), cleanupErr)
		}
	}()
	if ctx.Err() != nil {
		return false, nil
	}
	if err := writeAuthWatchBlock(output, renderAuthWatchBootstrap(sub.bootstrap)); err != nil {
		return false, safeAuthWatchFailure("写入 daemon 初始状态失败", err)
	}
	if recovering {
		if err := writeAuthWatchBlock(status, "daemon 状态连接已恢复，已显示当前状态。\n"); err != nil {
			return false, safeAuthWatchFailure("写入 daemon 重连提示失败", err)
		}
	}
	if observeIssues != nil {
		issueCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); observeIssues(issueCtx) }()
		defer func() { cancel(); <-done }()
	}
	for {
		event, err := sub.stream.Next(ctx)
		if ctx.Err() != nil {
			return false, nil
		}
		if err != nil {
			readErr = err
			return true, nil
		}
		block, err := renderAuthWatchEvent(event)
		if err != nil {
			return false, safeAuthWatchFailure("daemon 返回了无效状态事件", err)
		}
		if err := writeAuthWatchBlock(output, block); err != nil {
			return false, safeAuthWatchFailure("写入 daemon 状态事件失败", err)
		}
	}
}

func renderAuthWatchBootstrap(bootstrap contract.StateBootstrap) string {
	var output strings.Builder
	if len(bootstrap.Sessions.Sessions) == 0 {
		output.WriteString(terminal.RenderSessionList(terminal.PlainPresentation(), &bootstrap.Sessions))
	} else {
		fmt.Fprintf(&output, "当前 Session 状态（%d）：\n", len(bootstrap.Sessions.Sessions))
		for _, session := range bootstrap.Sessions.Sessions {
			output.WriteString(renderAuthWatchSession(session, containsSessionID(bootstrap.Sessions.CleanupRequiredSessionIDs, session.AuthenticationSessionID)))
		}
	}
	output.WriteString(terminal.RenderNetworkInterfaces(bootstrap.Network))
	return output.String()
}

func renderAuthWatchSession(session contract.SessionResult, cleanupRequired bool) string {
	p := terminal.PlainPresentation()
	var output strings.Builder
	output.WriteString(terminal.RenderSessionDetail(p, &session))
	output.WriteString(p.Label("revision："))
	output.WriteString(strconv.FormatUint(session.Revision, 10))
	output.WriteString("\n")
	output.WriteString(p.Label("意图："))
	output.WriteString(terminal.Sanitize(session.Intent))
	output.WriteString("\n")
	if session.ConfigurationID != "" {
		output.WriteString(p.Label("配置："))
		output.WriteString(terminal.Sanitize(session.ConfigurationID))
		output.WriteString("\n")
	}
	output.WriteString(p.Label("协议 Socket："))
	output.WriteString(terminal.Sanitize(session.ProtocolSocket.State))
	output.WriteString("\n")
	output.WriteString(p.Label("协议 Socket runGeneration："))
	output.WriteString(strconv.FormatUint(session.ProtocolSocket.RunGeneration, 10))
	output.WriteString("\n")
	if session.ProtocolSocket.UpdatedAt != nil {
		output.WriteString(p.Label("协议 Socket 更新时间："))
		output.WriteString(terminal.Sanitize(*session.ProtocolSocket.UpdatedAt))
		output.WriteString("\n")
	}
	appendAuthWatchEndpoint(&output, p, "本地", session.ProtocolSocket.LocalEndpoint)
	appendAuthWatchEndpoint(&output, p, "远端", session.ProtocolSocket.RemoteEndpoint)
	if cleanupRequired {
		output.WriteString("需要清理：运行 sidraviactl auth remove 释放此 Session。\n")
	}
	return output.String()
}

func appendAuthWatchEndpoint(output *strings.Builder, p *terminal.Presentation, label string, endpoint *contract.NetworkEndpoint) {
	if endpoint == nil {
		return
	}
	output.WriteString(p.Label("协议 Socket " + label + "端点："))
	output.WriteString(terminal.Sanitize(endpoint.Address))
	output.WriteByte(':')
	output.WriteString(strconv.FormatUint(uint64(endpoint.Port), 10))
	output.WriteString("\n")
}

func containsSessionID(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func renderAuthWatchEvent(event contract.StateEvent) (string, error) {
	switch event.Method {
	case contract.EventMethodSessionChanged:
		if event.SessionChanged == nil {
			return "", errors.New("missing Session changed payload")
		}
		return renderAuthWatchSession(event.SessionChanged.Session, event.SessionChanged.CleanupRequired), nil
	case contract.EventMethodSessionRemoved:
		if event.SessionRemoved == nil {
			return "", errors.New("missing Session removed payload")
		}
		var output strings.Builder
		fmt.Fprintf(&output, "Session 已移除：%s；revision：%s\n", terminal.Sanitize(event.SessionRemoved.SessionID), strconv.FormatUint(event.SessionRemoved.Revision, 10))
		return output.String(), nil
	case contract.EventMethodNetworkChanged:
		if event.NetworkChanged == nil {
			return "", errors.New("missing network changed payload")
		}
		return terminal.RenderNetworkInterfaces(*event.NetworkChanged), nil
	default:
		return "", errors.New("unknown state event method")
	}
}

func writeAuthWatchBlock(output io.Writer, block string) error {
	return terminal.NewPresentation(output).Complete(block)
}

func closeAuthWatchStream(stream contract.StateEventStream) error {
	if stream == nil {
		return nil
	}
	if err := stream.Close(); err != nil {
		return safeAuthWatchFailure("关闭 daemon 状态监听失败", err)
	}
	return nil
}

func closeAuthWatchConnection(connection daemonconn.Client) error {
	if connection == nil {
		return nil
	}
	if err := connection.Close(); err != nil {
		return safeAuthWatchFailure("关闭 daemon 连接失败", err)
	}
	return nil
}
