//go:build windows

package cef

import (
	"log/slog"
	"testing"
)

func TestWatchVerdictLevels(t *testing.T) {
	cases := []struct {
		name    string
		outcome int
		ms      uint64
		level   slog.Level
		cause   string
	}{
		{"shutdown 9s", 4, 9000, slog.LevelDebug, "still_referenced_before_deadline"},
		{"shutdown 10s", 4, 10000, slog.LevelWarn, "reference_never_released"},
		{"shutdown 30s", 4, 30000, slog.LevelWarn, "reference_never_released"},
		{"freed", 2, 5, slog.LevelDebug, "no_other_reference"},
		{"deadline", 3, 10000, slog.LevelWarn, "reference_never_released"},
		{"freed at shutdown", 5, 5, slog.LevelDebug, "no_other_reference_at_shutdown"},
		{"watch full", 6, 5, slog.LevelDebug, "watch_slots_full"},
	}
	for _, c := range cases {
		v, ok := watchVerdict(c.outcome, c.ms)
		if !ok || v.level != c.level || v.cause != c.cause {
			t.Errorf("%s: got ok=%v level=%v cause=%q, want %v %q", c.name, ok, v.level, v.cause, c.level, c.cause)
		}
	}
	if _, ok := watchVerdict(7, 0); ok {
		t.Error("unknown outcome should not be ok")
	}
}