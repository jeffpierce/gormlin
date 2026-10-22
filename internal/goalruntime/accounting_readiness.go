package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) completionAccountingReady(ctx context.Context, principal seam.OpaqueID, receipt seam.GoalReceipt, view seam.GoalView, accounting seam.GoalAccountingView) (bool, string) {
	if len(view.UnallocatedUsageAttemptIDs) > 0 {
		return false, "unallocated usage attempts remain"
	}
	for _, child := range view.ChildOriginRefs {
		if child.State == "outstanding" {
			return false, "delegated child work remains outstanding"
		}
	}
	if len(view.UsageMemberships) == 0 {
		return false, "completion has no canonical usage membership evidence"
	}
	byOperation := make(map[seam.OpaqueID][]seam.GoalAttemptAccounting)
	byAttempt := make(map[seam.OpaqueID]seam.GoalAttemptAccounting)
	for _, attempt := range accounting.Attempts {
		byAttempt[attempt.Membership.AttemptID] = attempt
		if attempt.OperationID != "" {
			byOperation[attempt.OperationID] = append(byOperation[attempt.OperationID], attempt)
		}
	}
	for _, membership := range view.UsageMemberships {
		attempt, ok := byAttempt[membership.AttemptID]
		if !ok || attempt.FinishedAt == nil {
			return false, "an attributed canonical usage attempt is not terminal"
		}
		if attempt.Coverage != "complete" && !attempt.NoEffectQualified {
			return false, "an attributed canonical usage attempt lacks complete evidence"
		}
	}
	operations := make(map[seam.OpaqueID]bool)
	if receipt.SourceOperation != "" {
		operations[receipt.SourceOperation] = true
	}
	for _, ref := range receipt.OperationRefs {
		if ref.OperationID != "" {
			operations[ref.OperationID] = true
		}
	}
	for operation := range byOperation {
		operations[operation] = true
	}
	if len(operations) == 0 {
		return false, "completion has no originating operation state evidence"
	}
	for operation := range operations {
		attempts := byOperation[operation]
		if len(attempts) == 0 {
			return false, "a completion-bound operation has no canonical usage attempt"
		}
		for _, attempt := range attempts {
			if attempt.FinishedAt == nil || (attempt.Coverage != "complete" && !attempt.NoEffectQualified) {
				return false, "a completion-bound operation lacks terminal covered usage"
			}
		}
		if r.operationStateReader == nil {
			return false, "durable operation state reader is not composed"
		}
		state, err := r.operationStateReader.ReadGoalOperationState(ctx, principal, operation)
		if err != nil {
			return false, "durable operation state could not be read"
		}
		if !state.Known || !state.Terminal || state.TerminalAt == nil {
			return false, "a completion-bound operation is not durably terminal"
		}
	}
	if accounting.Coverage != "complete" {
		return false, "goal usage coverage is incomplete"
	}
	return true, "completion accounting scope is terminal and covered"
}
