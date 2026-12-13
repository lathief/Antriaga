package logger

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

// Options configures the structured JSON logger.
type Options struct {
	Service         string
	Component       string
	Environment     string
	Version         string
	InstanceID      string
	Level           string
	IncludeSource   bool
	MaxMessageBytes int
	Output          io.Writer
}

// New creates a redacted structured JSON slog.Logger with standard service fields.
func New(opts Options) *slog.Logger {
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}
	maxBytes := opts.MaxMessageBytes
	if maxBytes <= 0 {
		maxBytes = 4096
	}

	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{
		Level:       parseLevel(opts.Level),
		AddSource:   opts.IncludeSource,
		ReplaceAttr: replaceAttr(maxBytes),
	})

	return slog.New(handler).With(
		slog.String("service", opts.Service),
		slog.String("component", opts.Component),
		slog.String("environment", opts.Environment),
		slog.String("version", opts.Version),
		slog.String("instance_id", opts.InstanceID),
	)
}

func parseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
