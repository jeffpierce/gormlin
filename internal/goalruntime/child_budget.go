package goalruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) GoalChildConversationGoals(conversation seam.OpaqueID) ([]seam.OpaqueID, error) {
	return r.store.ChildConversationGoals(conversation)
}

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
			if (view.State != seam.GoalActive && view.State != seam.GoalBlocked) || len(view.Spec.Budgets) == 0 {
				break
			}
			if view.Blocker != nil && (view.Blocker.Kind == goals.BlockerBudgetNotMeasurable || view.Blocker.Kind == goals.BlockerBudgetUsageUnreadable) {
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
				r.noteGoalState(id, state, "child_budget_boundary")
				r.notifyAccountingChange(ctx, id)
			}
			if boundary == "before_dispatch" && (state == seam.GoalActive || state == seam.GoalBlocked) {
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

func (r *Runtime) AttributeWokenChildUsage(ctx context.Context, snapshot seam.GoalExecutionSnapshot, attempt seam.OpaqueID) error {
	return r.store.AttributeWokenChildUsage(ctx, snapshot, attempt)
}

func (r *Runtime) RecordUnallocatedUsageAttempt(ctx context.Context, goal, attempt seam.OpaqueID, cause string) error {
	if err := r.store.RecordUnallocatedUsageAttempt(ctx, goal, attempt, cause); err != nil {
		return err
	}
	r.notifyAccountingChange(ctx, goal)
	return nil
}

var _ seam.GoalChildWakeAuthority = (*Runtime)(nil)
