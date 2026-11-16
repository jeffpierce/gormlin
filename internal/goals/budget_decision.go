package goals

import "github.com/jeffpierce/gormlin/internal/seam"

// Blocker kinds a budget can set. Only a budget nothing can measure stops a
// goal for measurement; a partial count never does.
const (
	BlockerBudgetNotMeasurable   = "budget_not_measurable"
	BlockerBudgetUsageUnreadable = "budget_usage_unreadable"
)

// budgetVerdict is what one boundary's budget observations decide. budget is
// the budget that decided, empty when none did.
type budgetVerdict struct {
	budget    seam.OpaqueID
	exhausted bool
	blocker   *seam.GoalBlocker
}

// judgeBudgets decides on what each budget has measured so far. A budget whose
// measured total reached its limit is used up, however partial the count. A
// budget whose usage records could not be read is measured again at the next
// boundary, and blocks the goal only when that read fails twice in a row. A
// budget whose basis or currency cannot be measured at all blocks the goal,
// because its limit could never stop it. previous holds the latest
// observation of each budget from earlier boundaries.
func judgeBudgets(selected []seam.GoalBudget, observed, previous []seam.GoalBudgetObservation) budgetVerdict {
	now, prior := indexBudgetObservations(observed), indexBudgetObservations(previous)
	for _, budget := range selected {
		if now[budget.BudgetID].State == "exhausted" {
			return budgetVerdict{budget: budget.BudgetID, exhausted: true}
		}
	}
	for _, budget := range selected {
		o := now[budget.BudgetID]
		switch {
		case o.Unmeasured == seam.GoalBudgetNotMeasurable:
			return budgetVerdict{budget: budget.BudgetID, blocker: &seam.GoalBlocker{Kind: BlockerBudgetNotMeasurable, Cause: o.Reason,
				MissingCoverage: []string{string(budget.BudgetID)}}}
		case o.Unmeasured == seam.GoalBudgetUsageUnreadable && prior[budget.BudgetID].Unmeasured == seam.GoalBudgetUsageUnreadable:
			return budgetVerdict{budget: budget.BudgetID, blocker: &seam.GoalBlocker{Kind: BlockerBudgetUsageUnreadable,
				Cause:           "The goal's usage could not be read at two turn boundaries in a row, so its budget cannot be checked: " + o.Reason,
				MissingCoverage: []string{string(budget.BudgetID)}}}
		}
	}
	return budgetVerdict{}
}

func indexBudgetObservations(list []seam.GoalBudgetObservation) map[seam.OpaqueID]seam.GoalBudgetObservation {
	out := make(map[seam.OpaqueID]seam.GoalBudgetObservation, len(list))
	for _, o := range list {
		out[o.BudgetID] = o
	}
	return out
}
