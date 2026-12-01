package palace

// similarity_attempt_log.go — Gormlin-native. How a failed similarity build
// attempt is logged (review of 8eb4d84e9, D1; gormlin:284; Jeff's levels,
// jeff:215: Debug "this happened, in detail", Info "this happened", Warn "about
// to break", Error "broke").
//
// Every caller of rebuildHeld (the write hook, a current read, graph and recall
// traversal, an explicit Rebuild) reports through attemptSettled, once:
//   - inputs moved underneath the attempt (ERR-GENERATION-STALE, a write racing
//     the publish) or the caller went away: DEBUG. The caller re-runs against
//     the newer View and the state converges; nobody has to act.
//   - any other failure: the once-per-outage counter. Each failed attempt is an
//     INFO receipt; the third consecutive failure with the same cause is the
//     outage's one WARN; the first success afterwards is one INFO recovered
//     line. A retry of the write hook is armed so the update lands by itself.

import (
	"context"
	"errors"
	"time"
)

// similarityWarnAfter is the consecutive same-cause failures that make a WARN.
const similarityWarnAfter = 3

func (p *SimilarityProjection) attemptSettled(database string, generation Generation, started time.Time, reuse bool, stage string, err error) {
	operation := "projection_rebuild"
	if reuse {
		operation = "projection_incremental"
	}
	switch {
	case err == nil:
		p.catchUpRecovered(database, operation, started)
	case similarityIsStale(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		p.diagnostic("debug", operation, database, generation, started, "superseded", err.Error(), "stage", stage,
			"effect", "inputs moved or the caller left during the attempt; it is re-run against the newer state")
	default:
		p.catchUpFailed(database, operation, stage, started, err)
	}
}

func (w *similarityWrites) initLocked() {
	if w.pending == nil {
		w.pending, w.retry, w.wake = map[string]bool{}, map[string]*time.Timer{}, make(chan struct{}, 1)
		w.failures, w.lastCause, w.warned = map[string]int{}, map[string]string{}, map[string]bool{}
	}
}

// catchUpFailed counts one real failure and arms the hook's retry.
func (p *SimilarityProjection) catchUpFailed(database, operation, stage string, started time.Time, err error) {
	p.writeMu.Lock()
	w := &p.writes
	w.initLocked()
	if w.lastCause[database] == err.Error() {
		w.failures[database]++
	} else {
		w.failures[database], w.lastCause[database] = 1, err.Error()
	}
	attempts := w.failures[database]
	level := "info"
	if attempts >= similarityWarnAfter && !w.warned[database] {
		level, w.warned[database] = "warn", true
	}
	if w.retry[database] == nil && !w.stopped {
		w.retry[database] = time.AfterFunc(similarityWriteRetry, func() {
			p.writeMu.Lock()
			delete(p.writes.retry, database)
			stopped := p.writes.stopped
			p.writeMu.Unlock()
			if !stopped {
				p.noteWritten(database)
			}
		})
	}
	p.writeMu.Unlock()
	p.diagnostic(level, operation, database, Generation{Database: database}, started, "pending", err.Error(),
		"stage", stage, "consecutive_failures", attempts,
		"effect", "neighbor update pending; retried, and landed by the next write or current read", "retry_in_ms", similarityWriteRetry.Milliseconds())
}

// catchUpRecovered ends an outage: one INFO recovered line, only if it failed.
func (p *SimilarityProjection) catchUpRecovered(database, operation string, started time.Time) {
	p.writeMu.Lock()
	failed, cause := p.writes.failures[database], p.writes.lastCause[database]
	delete(p.writes.failures, database)
	delete(p.writes.lastCause, database)
	delete(p.writes.warned, database)
	p.writeMu.Unlock()
	if failed > 0 {
		p.diagnostic("info", operation, database, Generation{Database: database}, started, "recovered", "",
			"failed_attempts", failed, "last_cause", cause, "effect", "pending neighbor update landed")
	}
}
