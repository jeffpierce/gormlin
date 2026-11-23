package diag

import (
	"fmt"
	"log/slog"
	"strings"
)

// LevelTrace sits below slog's Debug (-4) so the five operator-facing levels
// are ordered trace < debug < info < warn < error. slog has no built-in TRACE;
// -8 is the conventional value and leaves room between it and Debug.
const LevelTrace = slog.Level(-8)

// ParseLevel maps the configured logging_level name to a slog level. Only the
// five standard names are accepted (case-insensitive); anything else is an
// error so a typo can never silently select a different floor.
func ParseLevel(name string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trace":
		return LevelTrace, nil
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown logging level %q: want trace, debug, info, warn or error", name)
}

// LevelName is the lowercase operator-facing name of level; levels between the
// standard five report the nearest standard level at or below them.
func LevelName(level slog.Level) string {
	switch {
	case level <= LevelTrace:
		return "trace"
	case level <= slog.LevelDebug:
		return "debug"
	case level <= slog.LevelInfo:
		return "info"
	case level <= slog.LevelWarn:
		return "warn"
	}
	return "error"
}
