package goals

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logGoalLine writes the one line that explains a goal decision or lifecycle
// change. It is on without debug: a turn boundary's decision and a state
// change are durable receipts, and a goal that became blocked or ran out of
// budget is a warning, because it waits for the operator.
func logGoalLine(log *slog.Logger, message string, from, to seam.GoalState, attrs ...any) {
	if log == nil {
		return
	}
	attrs = append([]any{"module", "goals", "receipt", true}, attrs...)
	if from != to && (to == seam.GoalBlocked || to == seam.GoalBudgetExhausted) {
		log.Warn(message, attrs...)
		return
	}
	log.Info(message, attrs...)
}

// budgetLogAttrs names one budget's measurement for the log: the budget that
// decided, or else the first one selected.
func budgetLogAttrs(budgets []seam.GoalBudget, observed []seam.GoalBudgetObservation, deciding seam.OpaqueID) []any {
	if len(budgets) == 0 {
		return nil
	}
	pick := budgets[0]
	for _, b := range budgets {
		if b.BudgetID == deciding {
			pick = b
		}
	}
	o := indexBudgetObservations(observed)[pick.BudgetID]
	return []any{"budget_count", len(budgets), "budget_id", pick.BudgetID, "budget_kind", pick.Kind, "budget_limit", pick.Limit,
		"budget_unit", pick.Unit, "budget_counts", o.Counts, "measured_value", valueOrEmpty(o.ObservedValue), "budget_state", o.State,
		"coverage", o.Coverage, "linked_requests", o.LinkedRequests, "requests_without_counters", o.RequestsWithoutCounters,
		"cache_read_excluded", valueOrEmpty(o.CacheReadExcluded), "budget_unmeasured", o.Unmeasured, "budget_reason", o.Reason}
}

// logCommandStateChange writes the line for a command that changed a goal's
// state: an operator's pause, resume or stop, or an agent's block or complete.
func (s *Store) logCommandStateChange(receipt seam.GoalReceipt, from seam.GoalState, blocker *seam.GoalBlocker) {
	if s == nil {
		return
	}
	attrs := []any{"goal_id", receipt.GoalID, "goal_revision", receipt.Revision, "command_id", receipt.CommandID,
		"action", receipt.Action, "actor", receipt.Actor, "source_operation_id", receipt.SourceOperation, "from_state", from, "state", receipt.State,
		"source_conversation_id", receipt.SourceConversation, "source_human_message_id", receipt.SourceHumanMessage}
	if a := receipt.AgentAuthority; a != nil {
		attrs = append(attrs, "set_by_agent", a.StandingAgentID, "agent_role", a.Role, "agent_permission_tier", a.PermissionTier)
	}
	if receipt.State == seam.GoalBlocked && blocker != nil {
		attrs = append(attrs, "blocker_kind", blocker.Kind, "blocker_cause", blocker.Cause, "blocker_needs", blocker.Needs)
	}
	logGoalLine(s.log, "goal state changed by a command", from, receipt.State, attrs...)
}
