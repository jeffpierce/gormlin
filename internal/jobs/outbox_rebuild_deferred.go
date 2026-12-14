package jobs

import (
	"context"
	"time"
)

// RebuildOutbox performs one bounded recovery pass in the caller. Recovery no longer consults a parent
// transcript: the job file's delivery (enrolled with its saved publication) is the record that the wake
// reached the inbox queue, and a pending/held/incomplete delivery is queued again.
func (s *Store) RebuildOutbox(ctx context.Context) (int, error) {
	return s.refillOutbox(ctx)
}

// OutboxRecovery is what one RecoverOutbox pass did.
type OutboxRecovery struct {
	Retained int // retained command jobs listed
	Examined int // jobs looked at this pass (bounded by maxRebuildExamined)
	Queued   int // results put in the delivery queue
	Elapsed  time.Duration
}

// RecoverOutbox is the bounded recovery pass boot runs: for up to maxRebuildExamined retained terminal jobs
// whose delivery is not settled (pending, held that can change, or enrolled without its saved publication)
// it queues the result. An enrolled result with its saved publication is delivered and is neither read nor
// queued again.
//
// It may run at any time after boot, concurrently with the delivery pump. A job is queued at most once (the
// queue is keyed by job under the store lock, and the per-job claim keeps two passes off the same job), and
// a result that finishes meanwhile queues itself when its file is written. A pass that queues rows tells
// the queued-result observers, because the pump may already have taken its catch-up pass and would
// otherwise not look at the queue again until something else woke it. A failure is logged with its cause;
// the pump's own recovery pass (RecoverJobResults) is unaffected and retries.
func (s *Store) RecoverOutbox(ctx context.Context) (OutboxRecovery, error) {
	start := time.Now()
	var st refillStats
	queued, unreadable, _, err := s.refillOutboxCounted(ctx, maxRebuildExamined, &st)
	out := OutboxRecovery{Retained: st.retained, Examined: st.examined, Queued: queued, Elapsed: time.Since(start)}
	if unreadable > 0 {
		// The executor's catch-up skipped the rows this pass claimed: owe it the recovery retry, through the
		// same queued-result signal, or a result waits for an unrelated trigger.
		s.queued.retry.Store(true)
	}
	if queued > 0 || unreadable > 0 {
		s.resultQueued()
	}
	switch {
	case err == nil:
		s.log.Info("job result rebuild complete", "module", "jobs", "retained", out.Retained, "examined", out.Examined, "queued", out.Queued,
			"elapsed_ms", out.Elapsed.Milliseconds())
	case ctx != nil && ctx.Err() != nil:
		s.log.Info("job result rebuild stopped", "module", "jobs", "examined", out.Examined, "queued", out.Queued,
			"elapsed_ms", out.Elapsed.Milliseconds(), "cause", err.Error(),
			"effect", "the delivery pump's own recovery pass covers what was not examined")
	default:
		s.log.Warn("job result rebuild failed", "module", "jobs", "examined", out.Examined, "queued", out.Queued,
			"elapsed_ms", out.Elapsed.Milliseconds(), "cause", err.Error(),
			"effect", "results owed from before this start are queued by the delivery pump's recovery pass instead")
	}
	return out, err
}
