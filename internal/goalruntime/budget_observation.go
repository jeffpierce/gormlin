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
		observation := seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Unit: selected.Unit, State: "unavailable", Coverage: "unavailable", ObservedAt: at, Reason: "complete measurement is unavailable"}
		switch selected.Kind {
		case seam.GoalBudgetElapsed:
			seconds := strconv.FormatInt(int64(time.Since(view.CreatedAt).Seconds()), 10)
			observation.State, observation.Coverage, observation.ObservedValue, observation.Reason = "within_limit", "complete", &seconds, ""
		case seam.GoalBudgetTokens:
			if len(view.UsageAttemptIDs) == 0 {
				observation = emptyTokenBudgetObservation(ctx, r, selected, view, at)
				break
			}
			var attempts []seam.UsageAttemptView
			var readErr error
			if r.usage == nil {
				readErr = errors.New("usage authority is not composed")
			} else {
				attempts, readErr = r.usage.AttemptsByID(ctx, view.UsageAttemptIDs)
			}
			observation = tokenBudgetObservation(selected, view.UsageAttemptIDs, view.UnallocatedUsageAttemptIDs, attempts, readErr, at)
		case seam.GoalBudgetSpend:
			observation = r.spendBudgetObservation(ctx, selected, view, at)
		}
		if selected.Kind == seam.GoalBudgetSpend {
			observation.Basis = selected.Basis
		}
		out = append(out, observation)
	}
	return out
}

func emptyTokenBudgetObservation(ctx context.Context, runtime *Runtime, budget seam.GoalBudget, view seam.GoalView, at time.Time) seam.GoalBudgetObservation {
	observation := seam.GoalBudgetObservation{BudgetID: budget.BudgetID, State: "unavailable", Unit: budget.Unit, Coverage: "unavailable", ObservedAt: at}
	unmeasured := func(reason, stage string, cause error) seam.GoalBudgetObservation {
		observation.Reason = reason
		fields := []any{"goal_id", view.GoalID, "budget_id", budget.BudgetID, "coverage", observation.Coverage, "reason", reason}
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
		return unmeasured("complete accepted-work authorities are unavailable", "authority_composition", nil)
	}
	conversationReader, ok := runtime.operationStateReader.(seam.GoalAcceptedWorkReader)
	if !ok {
		return unmeasured("conversation authority cannot prove complete accepted-work history", "conversation_reader_capability", nil)
	}
	evidence, err := runtime.store.ReadGoalWorkEvidence(ctx, view.Target.PrincipalID, view.GoalID)
	if err != nil {
		return unmeasured("goal-owned work evidence is unavailable", "goal_work_evidence", err)
	}
	if evidence.Snapshots+evidence.Memberships+evidence.Unallocated+evidence.ChildOrigins+evidence.AttributionRepairs+evidence.CompletionSnapshots+evidence.Selections > 0 {
		return unmeasured("goal-owned work or attribution evidence exists without a complete token projection", "goal_work_evidence", nil)
	}
	history, err := conversationReader.ReadGoalAcceptedWork(ctx, seam.GoalAcceptedWorkQuery{
		GoalID: view.GoalID, Target: view.Target, CreatedAt: evidence.CreatedAt, StartToken: evidence.AcceptedWorkStart,
	})
	if err != nil {
		return unmeasured("exact conversation-chain accepted-work history is incomplete", "conversation_history", err)
	}
	if history.AcceptedOperationCount != 0 {
		return unmeasured("accepted provider work exists without a complete token projection", "conversation_history", nil)
	}
	if !history.Complete {
		reason := history.Reason
		if reason == "" {
			reason = "reader marked accepted-work coverage incomplete"
		}
		return unmeasured("exact conversation-chain accepted-work history is incomplete", "conversation_history", errors.New(reason))
	}
	zero := "0"
	observation.State, observation.Coverage, observation.ObservedValue, observation.ObservedAt, observation.Reason = "within_limit", "complete", &zero, history.ObservedAt, ""
	slog.Default().Info("goal empty-usage proof observed", "goal_id", view.GoalID, "budget_id", budget.BudgetID, "coverage", "complete", "accepted_operations", history.AcceptedOperationCount, "goal_snapshots", evidence.Snapshots, "memberships", evidence.Memberships, "unallocated", evidence.Unallocated, "child_origins", evidence.ChildOrigins, "attribution_repairs", evidence.AttributionRepairs, "completion_snapshots", evidence.CompletionSnapshots)
	return observation
}
