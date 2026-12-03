package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InstallResultObserver tells the store how to ask a parent transcript whether a job result was committed.
// It is cheap and must run before anything reads delivery state (the archive check
// PendingResultsForConversation and every recovery pass need it), so composition calls it synchronously.
func (s *Store) InstallResultObserver(committed ResultCommitted) error {
	if committed == nil {
		return jobErr(seam.CodeJobInvalid, "job result transcript observer is unavailable")
	}
	s.observerMu.Lock()
	s.committed = committed
	s.observerMu.Unlock()
	return nil
}

// RebuildOutbox installs the transcript observer and then performs one bounded recovery pass in the
// caller. Composition installs the observer synchronously and runs the pass later with RecoverOutbox.
func (s *Store) RebuildOutbox(ctx context.Context, committed ResultCommitted) (int, error) {
	if err := s.InstallResultObserver(committed); err != nil {
		return 0, err
	}
	return s.refillOutbox(ctx)
}

// OutboxRecovery is what one RecoverOutbox pass did.
type OutboxRecovery struct {
	Retained    int // retained command jobs listed
	Examined    int // jobs looked at this pass (bounded by maxRebuildExamined)
	Queued      int // results put in the delivery queue
	Unreadable  int // parents whose transcript could not be read for a reason other than being gone
	Transcripts int // parent transcript lookups made
	Elapsed     time.Duration
}

// RecoverOutbox is the bounded recovery pass the boot used to run inside composition: for up to
// maxRebuildExamined retained terminal jobs whose result has no delivery row it asks the parent transcript
// whether the result was committed and queues the ones that were not. The observer must be installed first.
//
// It may run at any time after boot has published, concurrently with the delivery pump. A job is queued at
// most once (the queue is keyed by job under the store lock, and the per-job claim keeps two passes off the
// same job), and a result that finishes meanwhile queues itself when its file is written. A pass that queues
// rows tells the queued-result observers, because the pump may already have taken its catch-up pass and
// would otherwise not look at the queue again until something else woke it. A failure is logged with its
// cause; the pump's own recovery pass (RecoverJobResults) is unaffected and retries.
func (s *Store) RecoverOutbox(ctx context.Context) (OutboxRecovery, error) {
	s.observerMu.RLock()
	installed := s.committed != nil
	s.observerMu.RUnlock()
	if !installed {
		err := jobErr(seam.CodeJobInvalid, "job result transcript observer is unavailable")
		s.log.Warn("job result rebuild failed", "module", "jobs", "cause", err.Error(), "effect", "no recovery pass ran; InstallResultObserver must come first")
		return OutboxRecovery{}, err
	}
	start := time.Now()
	var st refillStats
	queued, unreadable, _, err := s.refillOutboxCounted(ctx, maxRebuildExamined, &st)
	out := OutboxRecovery{Retained: st.retained, Examined: st.examined, Queued: queued, Unreadable: unreadable,
		Transcripts: st.transcripts, Elapsed: time.Since(start)}
	if unreadable > 0 {
		// The executor's catch-up skipped the rows this pass claimed: owe it the recovery retry, through the
		// same queued-result signal, or a result whose parent read failed waits for an unrelated trigger.
		s.queued.retry.Store(true)
		s.log.Debug("job result recovery retry owed to the executor", "module", "jobs", "unreadable", unreadable,
			"effect", "the next delivery read arms the executor's recovery retry")
	}
	if queued > 0 || unreadable > 0 {
		s.resultQueued()
	}
	switch {
	case err == nil:
		s.log.Info("job result rebuild complete", "module", "jobs", "retained", out.Retained, "examined", out.Examined, "queued", out.Queued,
			"unreadable", out.Unreadable, "transcripts_read", out.Transcripts, "elapsed_ms", out.Elapsed.Milliseconds())
	case ctx != nil && ctx.Err() != nil:
		s.log.Info("job result rebuild stopped", "module", "jobs", "examined", out.Examined, "queued", out.Queued,
			"transcripts_read", out.Transcripts, "elapsed_ms", out.Elapsed.Milliseconds(), "cause", err.Error(),
			"effect", "the delivery pump's own recovery pass covers what was not examined")
	default:
		s.log.Warn("job result rebuild failed", "module", "jobs", "examined", out.Examined, "queued", out.Queued,
			"transcripts_read", out.Transcripts, "elapsed_ms", out.Elapsed.Milliseconds(), "cause", err.Error(),
			"effect", "results owed from before this start are queued by the delivery pump's recovery pass instead")
	}
	return out, err
}
