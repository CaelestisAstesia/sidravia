package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"sidravia/internal/background/launch"
	"sidravia/internal/installation/layout"
)

type processLoggerKey struct{}

var silentProcessLogger = slog.New(slog.DiscardHandler)

// OpenCommand writes command diagnostics alongside the daemon logs, with
// the existing protection and startup rotation. Each component uses its
// own file. If the installation cannot be resolved, use the caller's sink.
func OpenCommand(ctx context.Context, fallback io.Writer, component string) context.Context {
	ns, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err == nil {
		resolved, err := layout.ResolveNamespace(ns)
		if err == nil {
			name := component
			if name == "ctl" {
				name = "cli"
			}
			path := filepath.Join(filepath.Dir(resolved.DaemonLogPath), name+".log")
			return WithProcessLogger(ctx, commandFile{path: path, fallback: fallback}, component)
		}
	}
	return WithProcessLogger(ctx, fallback, component)
}

// WithProcessLogger attaches diagnostics to the command context. Command
// receipts remain on stdout. Callers pass stderr or an existing private sink.
func WithProcessLogger(ctx context.Context, out io.Writer, component string) context.Context {
	level := slog.LevelDebug
	switch os.Getenv(launch.EnvLogLevel) {
	case "info":
		level = slog.LevelInfo
	case "trace":
		level = LevelTrace
	}
	logger := NewTextLogger(out, level).
		With("component", component, "pid", os.Getpid())
	return context.WithValue(ctx, processLoggerKey{}, logger)
}

// Process returns the logger owned by the command that initiated the operation.
func Process(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(processLoggerKey{}).(*slog.Logger); ok {
		return logger
	}
	return silentProcessLogger
}
