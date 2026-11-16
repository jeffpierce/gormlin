package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) budgetObservations(ctx context.Context, view seam.GoalView, at time.Time) []seam.GoalBudgetObservation {
	out := make([]seam.GoalBudgetObservation, 0, len(view.Spec.Budgets))
	for _, selected := range view.Spec.Budgets {
		var observation seam.GoalBudgetObservation
		switch selected.Kind {
		case seam.GoalBudgetElapsed:
			seconds := strconv.FormatInt(int64(time.Since(view.CreatedAt).Seconds()), 10)
			observation = seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Unit: selected.Unit, State: "within_limit", Coverage: "complete",
				ObservedValue: &seconds, ObservedAt: at, Counts: "seconds since the goal was created"}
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
	if len(view.UsageAttemptIDs) == 0 {
		observation := emptyUsageObservation(ctx, r, selected, view, at)
		observation.Counts = seam.GoalTokenBudgetCounts
		return observation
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
// yet: it is at zero. Coverage is complete only when the goal's own records and
// its conversation prove no provider work was accepted unlinked; otherwise it is
// partial and says why.
func emptyUsageObservation(ctx context.Context, runtime *Runtime, budget seam.GoalBudget, view seam.GoalView, at time.Time) seam.GoalBudgetObservation {
	zero := "0"
	observation := seam.GoalBudgetObservation{BudgetID: budget.BudgetID, State: "within_limit", Unit: budget.Unit, Coverage: "partial", ObservedValue: &zero, ObservedAt: at}
	unproven := func(reason, stage string, cause error) seam.GoalBudgetObservation {
		observation.Reason = reason
		fields := []any{"module", "goals", "goal_id", view.GoalID, "budget_id", budget.BudgetID, "coverage", observation.Coverage, "reason", reason}
		if stage != "" {
			fields = append(fields, "stage", stage)
		}
		if cause != nil {
			fields = append(fields, "cause_type", fmt.Sprintf("%T", cause), "cause", cause.Error())
		}
		slog.Default().Info("goal empty-usage proof observed", fields...)
		return observation
	}
	if runtime == nil || runtime.store == nil || runtime.operationStateReader == nil {
		return unproven("complete accepted-work authorities are unavailable", "authority_composition", nil)
	}
	conversationReader, ok := runtime.operationStateReader.(seam.GoalAcceptedWorkReader)
	if !ok {
		return unproven("conversation authority cannot prove complete accepted-work history", "conversation_reader_capability", nil)
	}
	evidence, err := runtime.store.ReadGoalWorkEvidence(ctx, view.Target.PrincipalID, view.GoalID)
	if err != nil {
		return unproven("goal-owned work evidence is unavailable", "goal_work_evidence", err)
	}
	if evidence.Snapshots+evidence.Memberships+evidence.Unallocated+evidence.ChildOrigins+evidence.AttributionRepairs+evidence.CompletionSnapshots+evidence.Selections > 0 {
		return unproven("goal-owned work or attribution evidence exists without a linked request", "goal_work_evidence", nil)
	}
	history, err := conversationReader.ReadGoalAcceptedWork(ctx, seam.GoalAcceptedWorkQuery{
		GoalID: view.GoalID, Target: view.Target, CreatedAt: evidence.CreatedAt, StartToken: evidence.AcceptedWorkStart,
	})
	if err != nil {
		return unproven("exact conversation-chain accepted-work history is incomplete", "conversation_history", err)
	}
	if history.AcceptedOperationCount != 0 {
		return unproven("accepted provider work exists without a linked request", "conversation_history", nil)
	}
	if !history.Complete {
		reason := history.Reason
		if reason == "" {
			reason = "reader marked accepted-work coverage incomplete"
		}
		return unproven("exact conversation-chain accepted-work history is incomplete", "conversation_history", errors.New(reason))
	}
	observation.Coverage, observation.ObservedAt = "complete", history.ObservedAt
	slog.Default().Info("goal empty-usage proof observed", "module", "goals", "goal_id", view.GoalID, "budget_id", budget.BudgetID, "coverage", "complete", "accepted_operations", history.AcceptedOperationCount, "goal_snapshots", evidence.Snapshots, "memberships", evidence.Memberships, "unallocated", evidence.Unallocated, "child_origins", evidence.ChildOrigins, "attribution_repairs", evidence.AttributionRepairs, "completion_snapshots", evidence.CompletionSnapshots)
	return observation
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
