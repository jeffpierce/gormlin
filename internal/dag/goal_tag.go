package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TagRunToGoal records a goal on a run that is still running: the same stamp
// recordRunGoal puts on a run submitted under the goal, so the goal's
// continuation waits for it (ReadGoalDAGRuns), its view lists it and Stop on
// the goal stops it. GoalTagOperationID says it was tagged, not submitted. A
// run of another principal is not found; a finished run or one that belongs to
// another goal is refused with that cause.
func (s *Store) TagRunToGoal(ctx context.Context, tag seam.GoalRunTag) (seam.GoalRunTagResult, error) {
	if s == nil || tag.RunID == "" || tag.GoalID == "" || tag.GoalRevision == 0 || tag.PrincipalID == "" || tag.OperationID == "" {
		return seam.GoalRunTagResult{}, invalid("goal_tag_scope", "The exact run, goal, goal revision, principal and tagging operation are required.")
	}
	var out seam.GoalRunTagResult
	var finished string
	err := s.mutate(tag.RunID, func(r *runDoc) error {
		if r.Principal != string(tag.PrincipalID) {
			return errNoChange
		}
		out.Found = true
		switch {
		case terminalGoalDAGRun(r.State):
			finished = r.State
			return conflict("goal_tag_run_finished", fmt.Sprintf("Jobs run %s already %s; only a running job can be added to a goal.", r.RunID, r.State))
		case r.GoalID == tag.GoalID:
			return errNoChange
		case r.GoalID != "":
			return conflict("goal_tag_other_goal", fmt.Sprintf("Jobs run %s already belongs to goal %s; a job belongs to one goal.", r.RunID, r.GoalID))
		}
		r.GoalID, r.GoalRevision, r.GoalTagOperationID = tag.GoalID, tag.GoalRevision, string(tag.OperationID)
		out.Added = true
		return nil
	})
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "run_missing" {
		return seam.GoalRunTagResult{}, nil
	}
	if err != nil {
		s.log.Info("DAG run goal tag refused", "module", "dag", "receipt", true, "run_id", tag.RunID, "goal_id", tag.GoalID,
			"operation_id", tag.OperationID, "run_state", finished, "cause", err.Error())
		return out, err
	}
	if out.Added {
		s.log.Info("DAG run attributed to goal", "module", "dag", "receipt", true, "run_id", tag.RunID, "goal_id", tag.GoalID,
			"goal_revision", tag.GoalRevision, "attribution", "tagged", "operation_id", tag.OperationID)
	}
	return out, nil
}

var _ seam.GoalRunTagger = (*Store)(nil)
