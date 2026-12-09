package goalruntime

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// spendBudgetObservation measures a spend budget at estimated API cost from
// the requests the goal holds so far. Requests without counters or without a
// price are not in the amount yet; the coverage says so and the goal is judged
// on the amount measured. A budget whose basis or currency cannot be measured
// at all, or whose records could not be read, is left unmeasured.
func (r *Runtime) spendBudgetObservation(ctx context.Context, selected seam.GoalBudget, view seam.GoalView, at time.Time) seam.GoalBudgetObservation {
	if selected.Basis == seam.GoalBudgetActualBilledCost {
		return notMeasurable(selected, at, "This spend budget uses actual billed cost, which Gormlin cannot measure: no provider billing records are connected. Edit the budget to Estimated API cost, then resume.")
	}
	if selected.Basis != seam.GoalBudgetEstimatedAPICost {
		return notMeasurable(selected, at, fmt.Sprintf("This spend budget's cost basis %q cannot be measured. Edit the budget to Estimated API cost, then resume.", selected.Basis))
	}
	ids := membershipIDs(view.UsageMemberships)
	accountingView := view
	if len(view.UsageMemberships) == 0 {
		ids = uniqueUsageAttemptIDs(view.UsageAttemptIDs)
		// ChildBudgetView supplies IDs without membership metadata. Rebuild only
		// the membership projection this accounting path needs to price them.
		accountingView.UsageMemberships = make([]seam.GoalUsageMembership, 0, len(ids))
		for _, id := range ids {
			accountingView.UsageMemberships = append(accountingView.UsageMemberships, seam.GoalUsageMembership{AttemptID: id})
		}
	}
	if len(ids) == 0 {
		observation := emptyUsageObservation(ctx, r, selected, view, at)
		observation.Counts = spendCounts
		return observation
	}
	capturedValuator, priced := r.valuator.(seam.UsageCapturedValuator)
	if r.usage == nil || !priced {
		return usageUnreadable(selected, at, "the usage store or the price records are not connected")
	}
	attempts, err := r.usage.AttemptsByID(ctx, ids)
	if err != nil {
		return usageUnreadable(selected, at, "the usage records could not be read: "+err.Error())
	}
	valuation, err := capturedValuator.ValueCapturedAttempts(ctx, attempts)
	if err != nil {
		return usageUnreadable(selected, at, "the price records could not be read: "+err.Error())
	}
	zero := "0"
	out := seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Basis: selected.Basis, Unit: selected.Unit, State: "within_limit", Coverage: "partial",
		ObservedValue: &zero, ObservedAt: at, Counts: spendCounts, LinkedRequests: len(ids), RequestsWithoutCounters: requestsWithoutCounters(ids, attempts)}
	for _, spend := range makeAccounting(accountingView, attempts, valuation, at).Spend {
		if spend.Kind != "estimated_api_cost" {
			continue
		}
		if spend.Currency != "" && spend.Currency != selected.Unit {
			return notMeasurable(selected, at, fmt.Sprintf("This spend budget is in %s but prices are in %s, so they cannot be compared. Edit the budget's currency to %s, then resume.",
				selected.Unit, spend.Currency, spend.Currency))
		}
		out.Coverage, out.Reason = spend.Coverage, spend.Reason
		out.VendorIDs = append([]string{}, spend.VendorIDs...)
		if spend.Amount != nil {
			out.ObservedValue = spend.Amount
		} else if spend.ValuedSubtotal != nil {
			out.ObservedValue = spend.ValuedSubtotal
		}
		return out
	}
	out.Reason = "no estimated API cost was found for the goal's requests"
	return out
}

func uniqueUsageAttemptIDs(ids []seam.OpaqueID) []seam.OpaqueID {
	seen := make(map[seam.OpaqueID]bool, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

const spendCounts = "estimated API cost of the goal's requests at published prices"

// requestsWithoutCounters counts linked requests the usage records hold no
// token counters for yet.
func requestsWithoutCounters(ids []seam.OpaqueID, views []seam.UsageAttemptView) int {
	byID := make(map[seam.OpaqueID]seam.UsageAttemptView, len(views))
	for _, view := range views {
		byID[view.Attribution.AttemptID] = view
	}
	missing := 0
	for _, id := range ids {
		if view, ok := byID[id]; !ok || !attemptTokens(view).known {
			missing++
		}
	}
	return missing
}
