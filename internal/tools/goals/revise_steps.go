package goals

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// reviseFromSaved turns any revise into a full-spec revise: it reads the
// goal's saved specification and replaces only the fields the agent sent
// (objective when non-empty; criteria, constraints, permissions, budgets and
// steps when present, so an empty list clears one). The target always comes
// from the saved goal. Building it from the current turn made every revise
// after the conversation moved on fail with 'revision cannot change the
// original target' (gormlin_bugs:481, Mon 2026-11-30 14:58 PT).
func reviseFromSaved(ctx context.Context, exec tools.ExecutionContext, principal seam.OpaqueID, p params, command *seam.GoalCommand) error {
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
	if p.Objective != "" {
		spec.Objective = p.Objective
	}
	if p.Criteria != nil {
		spec.CompletionCriteria = append([]string(nil), p.Criteria...)
	}
	if p.Constraints != nil {
		spec.Constraints = append([]string(nil), p.Constraints...)
	}
	if p.Permissions != nil {
		spec.Permissions = append([]string(nil), p.Permissions...)
	}
	if p.Budgets != nil {
		spec.Budgets = append([]seam.GoalBudget(nil), p.Budgets...)
	}
	if p.Steps != nil {
		spec.Steps = append([]seam.GoalStep(nil), *p.Steps...)
	}
	command.Spec = &spec
	return nil
}
