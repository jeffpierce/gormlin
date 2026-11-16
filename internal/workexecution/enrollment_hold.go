package workexecution

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// enrollHold is one enrolled origin's run of held reconcile attempts.
type enrollHold struct {
	attempts int
	since    time.Time
	keys     map[string]struct{}
}

// enrollmentHeld logs one held reconcile of an enrolled origin with what it
// waited on. Each distinct cause of one origin logs at WARN once; a repeat of
// it logs at DEBUG.
func (e *Executor) enrollmentHeld(origin seam.OpaqueID, err error, elapsed time.Duration) {
	class := causeClass(err)
	key := "enroll:" + string(origin) + ":" + class
	e.mu.Lock()
	hold := e.enrollHolds[string(origin)]
	if hold == nil {
		if len(e.enrollHolds) >= maxCacheEntries {
			e.enrollHolds = make(map[string]*enrollHold)
		}
		hold = &enrollHold{since: time.Now(), keys: map[string]struct{}{}}
		e.enrollHolds[string(origin)] = hold
	}
	hold.attempts++
	hold.keys[key] = struct{}{}
	attempt := hold.attempts
	retry := e.backoff[string(origin)].delay
	e.mu.Unlock()
	e.notes.Fail(e.log, slog.LevelWarn, key, class, "enrollment held", "work_origin_id", safeID(origin), "attempt", attempt,
		"elapsed", elapsed.Round(time.Millisecond), "retry_in", retry, "cause", boundedError(err), "detail", causeDetail(err),
		"effect", "enrolled work not advanced; retried with backoff")
}

// enrollmentAdvanced ends an origin's hold, if it had one, with one line.
func (e *Executor) enrollmentAdvanced(origin seam.OpaqueID, elapsed time.Duration) {
	e.mu.Lock()
	hold := e.enrollHolds[string(origin)]
	delete(e.enrollHolds, string(origin))
	e.mu.Unlock()
	if hold == nil {
		return
	}
	for key := range hold.keys {
		e.notes.Clear(key)
	}
	e.log.Info("enrollment advanced", "receipt", true, "work_origin_id", safeID(origin), "held_attempts", hold.attempts,
		"held_for", time.Since(hold.since).Round(time.Millisecond), "elapsed", elapsed.Round(time.Millisecond))
}
