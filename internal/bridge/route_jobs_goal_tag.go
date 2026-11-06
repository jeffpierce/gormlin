package bridge

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalChoices lists the active goals the operator can add a running job to.
func goalChoices(ctx context.Context, deps Deps) (any, error) {
	lister, ok := deps.GoalAuthority.(seam.GoalChoiceLister)
	if !ok {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Goals are unavailable on this host."}
	}
	choices, err := lister.ActiveGoalChoices(ctx, deps.Endpoint.PrincipalID)
	if err != nil {
		return nil, err
	}
	slog.Default().Debug("goal choices read for the jobs surface", "module", "goals", "active_goals", len(choices))
	return seam.JobGoalChoices{Goals: choices}, nil
}

// operatorGoalTag is the Jobs row's "Add to goal": the same host tag the
// agent's goal_tag tool calls, with the operator as actor. It has no tool
// call, so the tagging operation is a fresh id of its own.
func operatorGoalTag(ctx context.Context, deps Deps, q seam.JobGoalTagRequest) (any, error) {
	tagger, ok := deps.GoalAuthority.(seam.GoalJobTagger)
	if !ok {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Goal job tagging is unavailable on this host."}
	}
	if q.JobID == "" || q.GoalID == "" || q.StandingAgentID == "" {
		return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "Adding a job to a goal needs the job, the goal and its agent."}
	}
	return tagger.TagGoalJob(ctx, seam.GoalJobTag{GoalID: q.GoalID, JobID: q.JobID, PrincipalID: deps.Endpoint.PrincipalID,
		StandingAgentID: q.StandingAgentID, OperationID: seam.NewOpaqueID(), Actor: seam.GoalActorOperator})
}
