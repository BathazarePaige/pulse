// Package logs is the one way a Pulse service writes its logs.
package logs

import (
	"io"
	"log/slog"
)

// New returns a JSON logger that puts the service's name on every line.
func New(w io.Writer, service string, level slog.Level) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: utc})
	return slog.New(h).With("service", service)
}

// utc writes each line's time in UTC, to the millisecond.
func utc(groups []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey && len(groups) == 0 {
		a.Value = slog.StringValue(a.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	return a
}
