package goals

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// reviseStepsOnly turns a revise that carries only steps into a full-spec
// revise: it reads the goal's current specification and replaces just the step
// list, so the agent need not resend (or risk changing) the rest of the goal.
func reviseStepsOnly(ctx context.Context, exec tools.ExecutionContext, principal seam.OpaqueID, p params, command *seam.GoalCommand) error {
	if p.GoalID == "" {
		return errors.New("goal revise needs goal_id")
	}
	page, err := exec.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{GoalID: p.GoalID, PrincipalID: principal,
		StandingAgentID: exec.StandingAgentID, Limit: 1})
	if err != nil {
		return err
	}
	if len(page.Goals) != 1 {
		return errors.New("goal revise: the exact goal is unavailable to this agent")
	}
	spec := page.Goals[0].Spec
	spec.Steps = append([]seam.GoalStep(nil), *p.Steps...)
	command.Spec = &spec
	return nil
}
