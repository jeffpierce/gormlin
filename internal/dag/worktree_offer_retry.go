package dag

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// offerRetryDelays is the wait before each re-try of an offer that failed for a
// transient cause; its length is the number of retries (so three tries in all).
// A variable so a check can shorten it.
var offerRetryDelays = []time.Duration{2 * time.Second, 6 * time.Second}

// transientOfferError reports a failure that a repeat can plausibly cure: a
// deadline (a git read inside the offer ran out of time, often because another
// task was reading the same repository). A refusal about the branch or the
// worktree's contents is a fact about the worktree and is not repeated.
func transientOfferError(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "context deadline exceeded")
}

// offerWithRetry is offerOne with a bounded retry on transient causes. It does
// not retry once the caller's own context is done (the pass is being cancelled
// or has hit its deadline), because every further try would fail the same way.
// Each retry and the final give-up is logged with the attempt and the cause; a
// final failure's text says how many tries were made.
func (s *Store) offerWithRetry(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) (state string, proposal seam.OpaqueID, cause error) {
	log := s.admissionLogger(ctx)
	for try := 0; ; try++ {
		state, proposal, cause = s.offerOne(ctx, run, t, a)
		if cause == nil || state != "offer_failed" {
			return state, proposal, cause
		}
		if try >= len(offerRetryDelays) || !transientOfferError(cause) || ctx.Err() != nil {
			if try > 0 {
				cause = fmt.Errorf("after %d tries: %w", try+1, cause)
			}
			if transientOfferError(cause) && ctx.Err() != nil {
				cause = fmt.Errorf("%w (offer pass context ended: %v)", cause, ctx.Err())
			}
			return state, proposal, cause
		}
		delay := offerRetryDelays[try]
		log.Warn("DAG worktree offer failed transiently; retrying", "module", "dag", "run_id", run.RunID, "task_id", t.ID, "attempt_id", a.ID,
			"branch", a.Worktree.Branch, "try", try+1, "max_tries", len(offerRetryDelays)+1, "retry_in_ms", delay.Milliseconds(), "cause", cause.Error())
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}
