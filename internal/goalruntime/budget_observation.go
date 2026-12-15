package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) budgetObservations(ctx context.Context, view seam.GoalView, at time.Time) []seam.GoalBudgetObservation {
	out := make([]seam.GoalBudgetObservation, 0, len(view.Spec.Budgets))
	// Every boundary banks the goal's active time, budget or not: the goal view shows it.
	active := r.boundaryActiveTime(view)
	for _, selected := range view.Spec.Budgets {
		var observation seam.GoalBudgetObservation
		switch selected.Kind {
		case seam.GoalBudgetElapsed:
			observation = elapsedBudget(selected, active, at)
		case seam.GoalBudgetTokens:
			observation = r.tokenBudget(ctx, selected, view, at)
		case seam.GoalBudgetSpend:
			observation = r.spendBudgetObservation(ctx, selected, view, at)
			observation.Basis = selected.Basis
		default:
			observation = notMeasurable(selected, at, fmt.Sprintf("This build cannot measure a %q budget. Remove the budget, then resume.", selected.Kind))
		}
		out = append(out, observation)
	}
	return out
}

func (r *Runtime) tokenBudget(ctx context.Context, selected seam.GoalBudget, view seam.GoalView, at time.Time) seam.GoalBudgetObservation {
	if len(view.UsageAttemptIDs) == 0 && len(view.UnallocatedUsageAttemptIDs) == 0 {
		observation := emptyUsageObservation(selected, at)
		observation.Counts = seam.GoalTokenBudgetCounts
		return observation
	}
	if len(view.UsageAttemptIDs) == 0 {
		return tokenBudgetObservation(selected, nil, view.UnallocatedUsageAttemptIDs, nil, nil, at, r.reportCounterFault)
	}
	var attempts []seam.UsageAttemptView
	var readErr error
	if r.usage == nil {
		readErr = errors.New("the usage store is not connected")
	} else {
		attempts, readErr = r.usage.AttemptsByID(ctx, view.UsageAttemptIDs)
	}
	return tokenBudgetObservation(selected, view.UsageAttemptIDs, view.UnallocatedUsageAttemptIDs, attempts, readErr, at, r.reportCounterFault)
}

// notMeasurable is a budget whose basis or currency this host cannot measure,
// so its limit could never stop the goal; reason tells the operator the fix.
func notMeasurable(budget seam.GoalBudget, at time.Time, reason string) seam.GoalBudgetObservation {
	return seam.GoalBudgetObservation{BudgetID: budget.BudgetID, Basis: budget.Basis, Unit: budget.Unit, State: "unavailable", Coverage: "unavailable",
		ObservedAt: at, Reason: reason, Unmeasured: seam.GoalBudgetNotMeasurable}
}

// usageUnreadable is a budget whose usage or price records could not be read.
func usageUnreadable(budget seam.GoalBudget, at time.Time, reason string) seam.GoalBudgetObservation {
	return seam.GoalBudgetObservation{BudgetID: budget.BudgetID, Basis: budget.Basis, Unit: budget.Unit, State: "unavailable", Coverage: "unavailable",
		ObservedAt: at, Reason: reason, Unmeasured: seam.GoalBudgetUsageUnreadable}
}

// emptyUsageObservation measures a budget of a goal with no linked requests
// yet: it is at zero.
func emptyUsageObservation(budget seam.GoalBudget, at time.Time) seam.GoalBudgetObservation {
	zero := "0"
	return seam.GoalBudgetObservation{BudgetID: budget.BudgetID, State: "within_limit", Unit: budget.Unit, Coverage: "complete", ObservedValue: &zero, ObservedAt: at}
}

// reportCounterFault warns once per request whose cache-read count is larger
// than the input that holds it; the budget counts its output and cache writes.
func (r *Runtime) reportCounterFault(view seam.UsageAttemptView, share requestTokens) {
	if _, seen := r.counterFaults.LoadOrStore(view.Attribution.AttemptID, true); seen {
		return
	}
	c := view.Counters
	slog.Default().Warn("goal token budget: request cache-read count is larger than its input", "module", "goals",
		"attempt_id", view.Attribution.AttemptID, "input_tokens", valueOf(c.InputTokens), "cache_read_tokens", valueOf(c.CacheReadTokens),
		"output_tokens", valueOf(c.OutputTokens), "counted_tokens", share.counted,
		"effect", "the budget counts this request's output and cache writes; the goal continues")
}
