package goals

import (
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildConversationGoals returns all owning goals, including ambiguous owners.
func (s *Store) ChildConversationGoals(conversation seam.OpaqueID) ([]seam.OpaqueID, error) {
	owners, err := s.childConversationOwners(conversation)
	var ids []seam.OpaqueID
	for _, owner := range owners {
		if !slices.Contains(ids, owner.goal) {
			ids = append(ids, owner.goal)
		}
	}
	return ids, err
}

// ChildBudgetView reads current limits and all usage, including staged membership.
func (s *Store) ChildBudgetView(id seam.OpaqueID) (seam.GoalView, error) {
	g, err := s.load(id)
	if isMissingGoal(err) {
		return seam.GoalView{}, nil
	}
	if err != nil {
		return seam.GoalView{}, err
	}
	view := g.coreView()
	for _, m := range g.body.Memberships {
		view.UsageAttemptIDs = append(view.UsageAttemptIDs, m.AttemptID)
	}
	for _, u := range g.body.Unallocated {
		view.UnallocatedUsageAttemptIDs = append(view.UnallocatedUsageAttemptIDs, u.AttemptID)
	}
	return view, nil
}

// ObserveChildBudget banks the observation without creating a parent
// continuation decision. A concurrent lifecycle or limit change invalidates
// the observation so the caller can measure the current revision.
func (s *Store) ObserveChildBudget(view seam.GoalView, conversation, operation seam.OpaqueID, boundary string, at time.Time, supplied []seam.GoalBudgetObservation) (state seam.GoalState, stale bool, err error) {
	defer s.lockGoal(view.GoalID, "child_budget_boundary")()
	g, err := s.load(view.GoalID)
	if isMissingGoal(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	before := g.body.State
	if childGoalHeld(g) || seam.GoalEnded(before) || s.goalStopping(g.id()) {
		return before, false, nil
	}
	if g.revision() != view.Revision {
		return before, true, nil
	}
	budgets := g.body.Spec.Budgets
	observations, err := normalizeBudgetObservations(budgets, supplied, at)
	if err != nil {
		return before, false, err
	}
	previous := latestBudgetObservations(g.body.Budgets)
	verdict := judgeBudgets(budgets, observations, previous)
	state = before
	if verdict.exhausted {
		state = seam.GoalBudgetExhausted
	} else if verdict.blocker != nil && before == seam.GoalActive {
		state = seam.GoalBlocked
	}
	for _, observation := range observations {
		g.body.Budgets = appendBudgetObservation(g.body.Budgets, observation)
	}
	if state != before {
		recordBoundaryState(g, seam.GoalContinuationObservation{BoundaryOperationID: operation, GoalRevision: view.Revision},
			seam.GoalContinuationDecision{RecordedAt: at}, state, verdict.blocker)
	}
	g.trigger = "child_budget_boundary"
	if err := s.save(g); err != nil {
		return before, false, err
	}
	attrs := []any{"receipt", true, "goal_id", view.GoalID, "goal_revision", g.revision(), "conversation_id", conversation,
		"operation_id", operation, "boundary", boundary, "from_state", before, "state", state}
	s.logEvent("goal child budget boundary observed", append(attrs, budgetLogAttrs(budgets, observations, verdict.budget)...)...)
	return state, false, nil
}
