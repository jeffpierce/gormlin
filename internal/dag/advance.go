package dag

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Advance admits ready tasks one at a time. Each child admission is its own
// step, so a held sibling cannot undo a successful sibling.
func (s *Store) Advance(ctx context.Context, runID seam.OpaqueID, limit int) (int, error) {
	if limit < 0 || limit > maxPage {
		return 0, invalid("advance_bounds", "DAG advance bound is invalid")
	}
	if limit == 0 {
		limit = 25
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return 0, err
	}
	if err = s.advanceReviews(ctx, producer, runID); err != nil {
		return 0, err
	}
	// Tasks held for their goal are started by ReleaseGoalHeld, not paced here.
	count := 0
	ids, err := s.readyTaskIDs(runID)
	if err != nil {
		return count, err
	}
	var firstErr error
	for _, id := range ids {
		if count >= limit {
			break
		}
		_, admitErr := s.admitTask(ctx, producer, runID, id, false)
		if admitErr == nil {
			count++
			continue
		}
		if errors.Is(admitErr, errMergeSuperseded) {
			continue // The durable replacement triggers another pass.
		}
		s.log.Info("DAG admission refused", "module", "dag", "run_id", runID, "task_id", id, "cause", diagnosticCause(admitErr))
		if admissionNeedsReconciliation(admitErr) {
			return count, admitErr
		}
		var conflict *mergeConflictRefusal
		if !errors.As(admitErr, &conflict) {
			if holdErr := s.holdReadyTask(runID, id, admitErr); holdErr != nil && firstErr == nil {
				firstErr = holdErr
			}
		}
		if firstErr == nil {
			firstErr = admitErr
		}
	}
	return count, firstErr
}

// readyTaskIDs lists ready tasks, then held tasks that never had an attempt
// and were not held within the last second. A task held because its worktree
// could not be made waits for a Retry (worktree_hold.go).
func (s *Store) readyTaskIDs(runID seam.OpaqueID) ([]seam.OpaqueID, error) {
	var ids []seam.OpaqueID
	err := s.read(runID, func(r *runDoc) error {
		if r.StopRequested {
			return nil
		}
		cutoff := time.Now().UTC().Add(-time.Second)
		var heldIDs []seam.OpaqueID
		for _, t := range r.Tasks {
			if t.QueuedRetry != nil || t.Current != "" {
				continue
			}
			switch {
			case t.State == "ready":
				ids = append(ids, t.ID)
			case t.State == "held" && t.MergeConflict == nil && (t.WorktreeHold == nil || !t.WorktreeHold.Held) && len(t.Attempts) == 0 && !recentlyHeld(r, t.ID, cutoff):
				heldIDs = append(heldIDs, t.ID)
			}
		}
		ids = append(ids, heldIDs...)
		return nil
	})
	return ids, err
}

func recentlyHeld(r *runDoc, task seam.OpaqueID, cutoff time.Time) bool {
	for _, l := range r.Logs {
		if l.TaskID == string(task) && l.Event == "task_held" && parseTime(l.CreatedAt).After(cutoff) {
			return true
		}
	}
	return false
}

// refusalReason is the refused start's cause as a task reason.
func refusalReason(cause error) string {
	reason := "admission_refused"
	var typedErr seam.TypedError
	if errors.As(cause, &typedErr) && typedErr.UnderlyingCause.Type != "" {
		reason = typedErr.UnderlyingCause.Type
	}
	limit := 128
	reason = strings.TrimSpace(reason)
	if len(reason) > limit {
		reason = reason[:limit]
	}
	return reason
}

// holdReadyTask marks a task that could not be admitted as held, with the
// refusal's cause as the reason. Admission records merge conflicts separately.
func (s *Store) holdReadyTask(runID, taskID seam.OpaqueID, cause error) error {
	reason := refusalReason(cause)
	var notMade worktreeNotMade
	worktree := errors.As(cause, &notMade)
	return s.mutate(runID, func(r *runDoc) error {
		t := r.task(taskID)
		if r.StopRequested || t == nil || t.QueuedRetry != nil || t.MergeConflict != nil || (t.State != "ready" && t.State != "held") || t.Current != "" || len(t.Attempts) > 0 || (!worktree && t.State == "held" && t.Reason == reason) {
			return errNoChange
		}
		t.State, t.Reason = "held", reason
		if worktree {
			holdForWorktree(r, t, notMade.error)
		}
		r.appendLog("task_held", string(taskID), "", reason, "")
		refreshRunState(r)
		r.touch()
		return nil
	})
}
