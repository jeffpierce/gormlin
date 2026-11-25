package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TagRunToGoal records a goal on a run that is still running: the same stamp
// recordRunGoal puts on a run submitted under the goal, so the goal's
// continuation waits for it (ReadGoalDAGRuns), its view lists it and Stop on
// the goal stops it. GoalTagOperationID says it was tagged, not submitted. A
// run of another principal is not found. A finished run is left as it is (a
// logged no-op: there is nothing left for the goal to wait on or stop), and a
// run of another goal moves to this one (logged with the goal it left).
func (s *Store) TagRunToGoal(ctx context.Context, tag seam.GoalRunTag) (seam.GoalRunTagResult, error) {
	if s == nil || tag.RunID == "" || tag.GoalID == "" || tag.GoalRevision == 0 || tag.PrincipalID == "" || tag.OperationID == "" {
		return seam.GoalRunTagResult{}, invalid("goal_tag_scope", "The exact run, goal, goal revision, principal and tagging operation are required.")
	}
	var out seam.GoalRunTagResult
	var finished string
	var priorGoal seam.OpaqueID
	err := s.mutate(tag.RunID, func(r *runDoc) error {
		if r.Principal != string(tag.PrincipalID) {
			return errNoChange
		}
		out.Found = true
		switch {
		case terminalGoalDAGRun(r.State):
			finished = r.State
			return errNoChange
		case r.GoalID == tag.GoalID:
			return errNoChange
		}
		priorGoal = r.GoalID
		r.GoalID, r.GoalRevision, r.GoalTagOperationID = tag.GoalID, tag.GoalRevision, string(tag.OperationID)
		out.Added = true
		return nil
	})
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "run_missing" {
		return seam.GoalRunTagResult{}, nil
	}
	if err != nil {
		s.log.Warn("DAG run goal tag not saved", "module", "dag", "receipt", true, "run_id", tag.RunID, "goal_id", tag.GoalID,
			"operation_id", tag.OperationID, "cause", err.Error())
		return out, err
	}
	if finished != "" {
		s.log.Info("DAG run goal tag skipped: the run already finished", "module", "dag", "receipt", true, "run_id", tag.RunID,
			"goal_id", tag.GoalID, "operation_id", tag.OperationID, "run_state", finished, "effect", "nothing changed; a finished run has nothing for the goal to wait on")
	}
	if out.Added {
		attribution := "tagged"
		if priorGoal != "" {
			attribution = "moved"
		}
		s.log.Info("DAG run attributed to goal", "module", "dag", "receipt", true, "run_id", tag.RunID, "goal_id", tag.GoalID,
			"goal_revision", tag.GoalRevision, "attribution", attribution, "prior_goal_id", priorGoal, "operation_id", tag.OperationID)
	}
	return out, nil
}

var _ seam.GoalRunTagger = (*Store)(nil)
