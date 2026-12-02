package dag

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	holdKindRejected  = "rejected"
	holdKindNoVerdict = "no_verdict"
)

// reviewerOf is the task whose spec reviews t, if any.
func reviewerOf(r *runDoc, t *taskDoc) *taskDoc {
	for _, o := range r.Tasks {
		if o.Spec.Reviews != "" && o.Spec.Reviews == t.Key {
			return o
		}
	}
	return nil
}

// reviewHoldKind says whether t is held by a reviewer's verdict: a reviewed
// task its reviewer rejected, or a reviewer that finished without a verdict.
func reviewHoldKind(r *runDoc, t *taskDoc) string {
	if t.State != "held" || t.QueuedRetry != nil {
		return ""
	}
	if t.Spec.Reviews != "" && t.Reason == "review_no_verdict" {
		return holdKindNoVerdict
	}
	cause, _, _ := strings.Cut(t.Reason, ":")
	if (strings.HasPrefix(cause, "review_rejected") || cause == causeNoHigherMember || cause == causeAttemptBound) && reviewerOf(r, t) != nil {
		return holdKindRejected
	}
	return ""
}

// latestVerdict is the newest verdict the reviewer logged.
func latestVerdict(rv *taskDoc) *verdictDoc {
	for i := len(rv.Attempts) - 1; i >= 0; i-- {
		if v := rv.Attempts[i].Verdict; v != nil {
			return v
		}
	}
	return nil
}

func attemptsText(n int) string {
	if n == 1 {
		return "1 attempt"
	}
	return fmt.Sprintf("%d attempts", n)
}

// reviewHoldDescription reads only run state and never calls an external pool.
func reviewHoldDescription(r *runDoc, t *taskDoc) *seam.DAGReviewHold {
	kind := reviewHoldKind(r, t)
	if kind == "" {
		return nil
	}
	h := &seam.DAGReviewHold{Kind: kind, Attempts: len(t.Attempts), Actions: []seam.DAGTaskAction{seam.DAGActionAcceptAnyway}, RetryChoices: []seam.DAGRetryChoice{}}
	if kind == holdKindNoVerdict {
		h.Cause = "review_no_verdict"
		h.Summary = fmt.Sprintf("Held: reviewer finished without a verdict (%s)", attemptsText(h.Attempts))
	} else {
		h.Cause, _, _ = strings.Cut(t.Reason, ":")
		if v := latestVerdict(reviewerOf(r, t)); v != nil {
			h.FirstReason = cutText(strings.TrimSpace(firstLine(v.Reasons)), 200)
		}
		h.Summary = fmt.Sprintf("Held: reviewer rejected (%s)", attemptsText(h.Attempts))
		if h.Cause == causeNoHigherMember {
			h.Summary += "; the pool has no higher-level member"
		}
		if h.FirstReason != "" {
			h.Summary += " · " + h.FirstReason
		}
	}
	return h
}

// reviewHold builds the host's record of a review hold for the snapshot.
func (s *Store) reviewHold(ctx context.Context, r *runDoc, t *taskDoc) *seam.DAGReviewHold {
	h := reviewHoldDescription(r, t)
	if h == nil {
		return nil
	}
	if attemptBoundReached(t) {
		// One more attempt is impossible, so none is offered (admission would refuse it).
		h.Summary += fmt.Sprintf("; all %d attempts are used, so no further attempt can start: accept_anyway or cancel_task", maxAttempts)
	} else if h.Kind == holdKindRejected && attemptBoundReached(reviewerOf(r, t)) {
		// Retrying the reviewed task also requires another reviewer attempt.
		h.Summary += fmt.Sprintf("; the reviewer has used all %d attempts and cannot review another result: accept_anyway or cancel_task", maxAttempts)
	} else if h.Kind == holdKindNoVerdict {
		h.RetryChoices = append(h.RetryChoices, seam.DAGRetryChoice{ID: "rerun", Label: "Run the reviewer again"})
	} else {
		h.RetryChoices = s.retryChoices(ctx, t)
	}
	if len(h.RetryChoices) > 0 {
		h.Actions = append(h.Actions, seam.DAGActionRetryAt)
	}
	h.Actions = append(h.Actions, seam.DAGActionCancelTask)
	return h
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// retryChoices lists where a retry_at ruling can send a rejected task: each
// member of its pool, or its pinned model.
func (s *Store) retryChoices(ctx context.Context, t *taskDoc) []seam.DAGRetryChoice {
	ref := t.Binding.RouteModel
	if ref == nil || !ref.IsPool() {
		label := "Same model, one more attempt"
		if ref != nil && ref.VendorModelID != "" {
			label = "Same pinned model (" + ref.VendorModelID + "), one more attempt"
		}
		return []seam.DAGRetryChoice{{ID: "pinned", Label: label}}
	}
	pools := s.reviewPools()
	if pools == nil {
		return nil
	}
	pool, found, err := pools.Get(ctx, ref.PoolID)
	if err != nil || !found {
		return nil
	}
	out := make([]seam.DAGRetryChoice, 0, len(pool.Members))
	for i, m := range pool.Members {
		c := seam.DAGRetryChoice{ID: fmt.Sprintf("member:%d", i), Label: fmt.Sprintf("Member %d · %s", i+1, m.Route.VendorModelID)}
		if l := m.LevelOf(); l >= 0 {
			c.Level = &l
			c.Label = fmt.Sprintf("Level %d · %s", l, m.Route.VendorModelID)
		}
		out = append(out, c)
	}
	return out
}
