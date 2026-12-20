// Package logx builds the services' loggers: JSON lines that keep only the
// attributes on an allow-list, so no IP address, user agent, identity, secret
// or time can reach a log by accident.
package logx

import (
	"io"
	"log/slog"
)

// New returns a logger that writes one JSON object per line to w. Each line
// has the level, the message and only those top-level attributes whose key is
// in allowed. Attributes inside groups are always dropped.
//
// The time is always dropped too: the container runtime already records when a
// line was written, and on the submission path no time may be logged at all
// (SR9). The source position is never added.
func New(w io.Writer, allowed ...string) *slog.Logger {
	keep := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		keep[k] = true
	}
	opts := &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			switch {
			case len(groups) > 0, a.Key == slog.TimeKey:
				return slog.Attr{}
			case a.Key == slog.LevelKey, a.Key == slog.MessageKey, keep[a.Key]:
				return a
			default:
				return slog.Attr{}
			}
		},
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}
