package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func priorRunWriteUnconfirmed(err error) bool {
	return hasUnknownRunWrite(err, 0)
}

func hasUnknownRunWrite(err error, depth int) bool {
	if err == nil {
		return false
	}
	if depth >= 64 { // A cyclic or excessively deep cause cannot prove absence.
		return true
	}
	if prior, ok := err.(*runWriteDispositionError); ok && prior.AttemptedHere {
		return true
	}
	if typed, ok := err.(seam.TypedError); ok && (typed.UnderlyingCause.Type == "run_write_unconfirmed" || typed.UnderlyingCause.Type == "run_catalog_unconfirmed" || typed.UnderlyingCause.Type == "run_write_capacity") {
		return true
	}
	if typed, ok := err.(*seam.TypedError); ok && typed != nil && (typed.UnderlyingCause.Type == "run_write_unconfirmed" || typed.UnderlyingCause.Type == "run_catalog_unconfirmed" || typed.UnderlyingCause.Type == "run_write_capacity") {
		return true
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range many.Unwrap() {
			if hasUnknownRunWrite(cause, depth+1) {
				return true
			}
		}
		return false
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		return hasUnknownRunWrite(one.Unwrap(), depth+1)
	}
	return false
}

// Only this call's explicit no-write disposition permits disposal. In
// particular, a nested earlier disposition does not describe this resource.
func failedReservationDisposition(runID seam.OpaqueID, err error, discard, retain func()) {
	if disposition, ok := err.(*runWriteDispositionError); ok && disposition.RunID == runID && !disposition.AttemptedHere && !priorRunWriteUnconfirmed(disposition.Cause) {
		discard()
		return
	}
	retain()
}

func (s *Store) failedReservationWorktree(ctx context.Context, run *runDoc, taskID, attemptID seam.OpaqueID, wt *worktreeDoc, err error) bool {
	discarded := false
	failedReservationDisposition(run.RunID, err, func() {
		discarded = s.discardWorktree(ctx, run, wt, err) == nil
	}, func() {
		if wt != nil {
			s.admissionLogger(ctx).Warn("DAG reservation outcome unconfirmed", "module", "dag", "run_id", run.RunID, "task_id", taskID,
				"attempt_id", attemptID, "branch", wt.Branch, "path", wt.Path, "cause", diagnosticCause(err),
				"effect", "worktree kept; check the saved run and inspect the worktree before retrying")
		}
	})
	return discarded
}
