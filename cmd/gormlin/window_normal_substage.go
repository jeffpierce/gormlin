package main

import (
	"log/slog"
	"time"
)

// substageTimer splits one composition step into named parts so the next cut
// can be designed from numbers: the runtime step costs 0.6-0.8 s and the goals
// step 0.3 s, and the per-step line alone cannot say which part is slow. Each
// mark logs the time since the previous mark (or since the timer started).
// A timer belongs to the one step goroutine that made it; it is not shared.
type substageTimer struct {
	log   *slog.Logger
	stage string
	last  time.Time
}

func newSubstageTimer(log *slog.Logger, stage string) *substageTimer {
	return &substageTimer{log: log, stage: stage, last: time.Now()}
}

func (t *substageTimer) mark(substage string) {
	now := time.Now()
	t.log.Info("window composition substage", "module", "cli", "stage", t.stage, "substage", substage,
		"elapsed_ms", now.Sub(t.last).Milliseconds(),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	t.last = now
}
