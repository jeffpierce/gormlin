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
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if r.GoalID != q.GoalID || terminalGoalDAGRun(r.State) {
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

var _ seam.GoalDAGRunReader = (*Store)(nil)
