package goalruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) GoalChildConversationGoals(ctx context.Context, conversation seam.OpaqueID) ([]seam.OpaqueID, error) {
	if err := r.recoverChildConversation(ctx, conversation); err != nil {
		return nil, err
	}
	return r.store.ChildConversationGoals(conversation)
}

// CheckGoalChildBudget uses the same counters and limits as the primary turn
// boundary, without deciding the parent goal's next turn.
func (r *Runtime) CheckGoalChildBudget(ctx context.Context, ids []seam.OpaqueID, conversation, operation seam.OpaqueID, boundary string) error {
	for _, id := range ids {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			view, err := r.store.ChildBudgetView(id)
			if err != nil {
				return err
			}
			if view.GoalID == "" || seam.GoalEnded(view.State) || seam.GoalChildWorkHeld(view.State) || len(view.Spec.Budgets) == 0 {
				break
			}
			if view.State == seam.GoalBlocked && view.Blocker != nil &&
				(view.Blocker.Kind == goals.BlockerBudgetNotMeasurable || view.Blocker.Kind == goals.BlockerBudgetUsageUnreadable) {
				break
			}
			at := time.Now().UTC()
			observations := r.budgetObservations(ctx, view, at)
			state, stale, err := r.store.ObserveChildBudget(view, conversation, operation, boundary, at, observations)
			if err != nil {
				return err
			}
			if stale {
				continue
			}
			if state != view.State {
				r.noteGoalState(view.GoalID, state, "child_budget_boundary")
				r.notifyAccountingChange(ctx, view.GoalID)
			}
			if state == seam.GoalActive && boundary == "before_dispatch" {
				for _, observation := range observations {
					if observation.Unmeasured == seam.GoalBudgetUsageUnreadable {
						return errors.New(observation.Reason)
					}
				}
			}
			break
		}
	}
	return nil
}
