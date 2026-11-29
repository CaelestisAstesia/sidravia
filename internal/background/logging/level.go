package logging

import (
	"io"
	"log/slog"
)

// LevelTrace is below Debug. Commands decide which fields each level permits.
const LevelTrace = slog.Level(-8)

// NewTextLogger keeps the level names and stable fields consistent across
// independent process logs.
func NewTextLogger(out io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.LevelKey && attr.Value.Any() == LevelTrace {
				return slog.String(slog.LevelKey, "TRACE")
			}
			return attr
		},
	}))
}
