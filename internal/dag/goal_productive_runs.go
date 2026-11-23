package dag

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalDAGRuns observes every unfinished Jobs run whose file records this
// Goal (stamped at submission, see recordRunGoal). There is intentionally no
// page limit: omission could continue early.
func (s *Store) ReadGoalDAGRuns(ctx context.Context, q seam.GoalDAGRunQuery) ([]seam.GoalDAGRunObservation, error) {
	if s == nil || q.GoalID == "" || q.StandingAgentID == "" {
		return nil, invalid("goal_runs_scope", "The exact selected Goal is required.")
	}
	var out []seam.GoalDAGRunObservation
	var skipped []seam.OpaqueID
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if r.GoalID != q.GoalID || terminalGoalDAGRun(r.State) {
				continue
			}
			if goalHeldOnly(r) {
				// Every unfinished task waits for this goal to be resumed. Counting the run as
				// running work would make the Resume wait for the run and the run wait for
				// the Resume.
				skipped = append(skipped, r.RunID)
				continue
			}
			stamp, parseErr := time.Parse(time.RFC3339Nano, r.CreatedAt)
			if parseErr != nil {
				return invalid("goal_runs_created_at", "A Jobs run for this Goal has an invalid creation time.")
			}
			out = append(out, seam.GoalDAGRunObservation{RunID: r.RunID, CallerOperationID: seam.OpaqueID(r.CallerOperationID),
				CallerToolCallID: seam.OpaqueID(r.CallerToolCallID), PrincipalID: seam.OpaqueID(r.Principal),
				ParentConversationID: r.Parent.ConversationID, CallerStandingAgentID: r.Parent.StandingAgentID,
				GoalOwnerStandingAgentID: q.StandingAgentID, State: r.State, Revision: r.Revision,
				CreatedAt: stamp.UTC(), GoalID: r.GoalID, GoalRevision: r.GoalRevision})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, id := range skipped {
		s.log.Info("DAG run not counted as running work: its tasks wait for the goal", "module", "dag", "receipt", true, "goal_id", q.GoalID,
			"run_id", id, "cause", seam.CauseGoalNotActive, "effect", "the goal does not wait on this run; its held tasks start when the goal is active")
	}
	s.log.Debug("goal DAG runs read", "module", "dag", "goal_id", q.GoalID, "outstanding", len(out))
	return out, nil
}

func terminalGoalDAGRun(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	default:
		return false
	}
}

// ListGoalRuns returns every Jobs run whose file records this Goal, running and
// finished, newest first. The list is bounded by limit (callers pass
// seam.MaxGoalRuns); more reports that older runs were left out. This is a
// display read only: the continuation decision uses ReadGoalDAGRuns.
func (s *Store) ListGoalRuns(ctx context.Context, goalID seam.OpaqueID, limit int) ([]seam.GoalRunRef, bool, error) {
	if s == nil || goalID == "" || limit < 1 {
		return nil, false, invalid("goal_runs_scope", "The exact selected Goal and a positive limit are required.")
	}
	var found []seam.GoalRunRef
	err := s.readAll(func(all []*runDoc) error {
		for i := len(all) - 1; i >= 0; i-- { // readAll sorts oldest first
			r := all[i]
			if r.GoalID != goalID {
				continue
			}
			stamp, _ := time.Parse(time.RFC3339Nano, r.CreatedAt)
			found = append(found, seam.GoalRunRef{RunID: r.RunID, Title: r.Title, State: r.State, CreatedAt: stamp.UTC(), Tagged: r.GoalTagOperationID != ""})
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	more := len(found) > limit
	if more {
		found = found[:limit]
	}
	s.log.Debug("goal runs listed", "module", "dag", "goal_id", goalID, "returned", len(found), "more", more, "limit", limit)
	return found, more, nil
}

var _ seam.GoalDAGRunReader = (*Store)(nil)
var _ seam.GoalRunLister = (*Store)(nil)
