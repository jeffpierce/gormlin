package goals

import (
	"fmt"
	"math/big"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// normalizeBudgetObservations pairs each selected budget with its observation
// and sets its state from the measured value alone: at or over the limit it is
// exhausted, under it within limit, whatever the coverage. An observation of a
// budget that changed while it was measured, or none at all, measures nothing
// at this boundary; the next boundary measures the budget as it is then.
func normalizeBudgetObservations(selected []seam.GoalBudget, supplied []seam.GoalBudgetObservation, at time.Time) ([]seam.GoalBudgetObservation, error) {
	byID := make(map[seam.OpaqueID]seam.GoalBudgetObservation, len(supplied))
	for _, observation := range supplied {
		if observation.BudgetID == "" || byID[observation.BudgetID].BudgetID != "" {
			return nil, fmt.Errorf("goals: duplicate or empty budget observation id")
		}
		if observation.State != "unavailable" && observation.State != "within_limit" && observation.State != "exhausted" {
			return nil, fmt.Errorf("goals: invalid budget observation state")
		}
		byID[observation.BudgetID] = observation
	}
	result := make([]seam.GoalBudgetObservation, 0, len(selected))
	for _, budget := range selected {
		observation, ok := byID[budget.BudgetID]
		if !ok || observation.Unit != budget.Unit || budget.Kind == seam.GoalBudgetSpend && observation.Basis != budget.Basis {
			observation = seam.GoalBudgetObservation{BudgetID: budget.BudgetID, Basis: budget.Basis, Unit: budget.Unit, Coverage: "unavailable", ObservedAt: at,
				Reason: "the budget changed while it was measured; it is measured again at the next turn boundary"}
		}
		observation.State = measuredState(budget, &observation)
		if observation.ObservedAt.IsZero() {
			observation.ObservedAt = at
		}
		result = append(result, observation)
	}
	// An operator may remove a budget while its measurement is in flight.
	// Those observations do not select it again or invalidate the boundary.
	return result, nil
}

// measuredState compares the measured value with the budget's limit. A value
// that is not a count of the budget's unit is dropped, so it measures nothing.
func measuredState(budget seam.GoalBudget, observation *seam.GoalBudgetObservation) string {
	if observation.ObservedValue == nil {
		return "unavailable"
	}
	value, ok := new(big.Rat).SetString(*observation.ObservedValue)
	limit, limitOK := new(big.Rat).SetString(budget.Limit)
	if !ok || !limitOK || value.Sign() < 0 || budget.Kind != seam.GoalBudgetSpend && !value.IsInt() {
		observation.ObservedValue = nil
		observation.Reason = "the measured value is not a count of " + budget.Unit + "; it is measured again at the next turn boundary"
		return "unavailable"
	}
	if value.Cmp(limit) >= 0 {
		return "exhausted"
	}
	return "within_limit"
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func cloneBudgetObservations(in []seam.GoalBudgetObservation) []seam.GoalBudgetObservation {
	// Keep a known-empty collection distinct from unavailable evidence. The
	// continuation wire requires [] when no budgets were selected.
	out := make([]seam.GoalBudgetObservation, len(in))
	copy(out, in)
	for i := range out {
		if out[i].ObservedValue != nil {
			v := *out[i].ObservedValue
			out[i].ObservedValue = &v
		}
		if out[i].CacheReadExcluded != nil {
			v := *out[i].CacheReadExcluded
			out[i].CacheReadExcluded = &v
		}
	}
	return out
}

func projectMissingContinuationBudgets(item *seam.GoalContinuationDecision, selected []seam.GoalBudget) {
	if item.Target.SuccessorLinks == nil {
		item.Target.SuccessorLinks = []seam.GoalTargetSuccessor{}
	}
	item.BudgetObservations = make([]seam.GoalBudgetObservation, 0, len(selected))
	for _, budget := range selected {
		item.BudgetObservations = append(item.BudgetObservations, seam.GoalBudgetObservation{
			BudgetID: budget.BudgetID, Basis: budget.Basis, State: "unavailable", Unit: budget.Unit,
			Coverage: "unavailable", ObservedAt: item.RecordedAt,
			Reason: "historical budget evidence was not retained",
		})
	}
}
