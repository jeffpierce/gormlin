package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A retry_at answers one hold, not whichever rejection is current after a
// competing write. Include the reviewer attempt: it can change even when the
// task under review has not run again.
type reviewRetryTarget struct {
	attempt, reviewer, reviewAttempt seam.OpaqueID
	kind, reason                     string
	verdict                          verdictDoc
}

func retryTarget(run *runDoc, id seam.OpaqueID) reviewRetryTarget {
	t := run.task(id)
	if t == nil {
		return reviewRetryTarget{}
	}
	target := reviewRetryTarget{attempt: t.Current, kind: reviewHoldKind(run, t), reason: t.Reason}
	if target.kind == holdKindRejected {
		rv := reviewerOf(run, t)
		target.reviewer, target.reviewAttempt = rv.ID, rv.Current
		if a := run.currentAttempt(rv); a != nil && a.Verdict != nil {
			target.verdict = *a.Verdict
		}
	}
	return target
}

// Only run_changed proves that the exact writer never entered. Re-read under
// the run lock and repeat the original checks; never replay an uncertain save.
func (s *Store) saveReviewRetry(ctx context.Context, cmd seam.DAGTaskCommand, original *runDoc, apply func(*runDoc) error) error {
	target := retryTarget(original, cmd.TaskID)
	for retries := 0; ; retries++ {
		err := s.admissionMutate(ctx, cmd.RunID, func(run *runDoc) error {
			if retryTarget(run, cmd.TaskID) != target {
				return conflict("review_hold_changed", "The review hold changed before the ruling could be saved.")
			}
			return apply(run)
		})
		var typed seam.TypedError
		if retries >= 3 || ctx.Err() != nil || !errors.As(err, &typed) || typed.Code != seam.CodeDAGConflict || typed.UnderlyingCause.Type != "run_changed" {
			return err
		}
		s.admissionLogger(ctx).Info("DAG retry_at rechecking review hold after competing write", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "command_id", cmd.CommandID, "attempt_id", target.attempt, "retry", retries+1, "cause", typed.UnderlyingCause.Type)
	}
}
