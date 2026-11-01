package goals

import (
	"fmt"
	"math/big"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func normalizeBudgetObservations(selected []seam.GoalBudget, supplied []seam.GoalBudgetObservation, at time.Time) ([]seam.GoalBudgetObservation, error) {
	byID := make(map[seam.OpaqueID]seam.GoalBudgetObservation, len(supplied))
	for _, observation := range supplied {
		if observation.BudgetID == "" || byID[observation.BudgetID].BudgetID != "" {
			return nil, fmt.Errorf("goals: duplicate or empty budget observation id")
		}
		byID[observation.BudgetID] = observation
	}
	result := make([]seam.GoalBudgetObservation, 0, len(selected))
	for _, budget := range selected {
		observation, ok := byID[budget.BudgetID]
		if !ok {
			observation = seam.GoalBudgetObservation{BudgetID: budget.BudgetID, Basis: budget.Basis, State: "unavailable", Unit: budget.Unit, Coverage: "unavailable", ObservedAt: at, Reason: "selected budget evidence was not supplied"}
		}
		if observation.State != "unavailable" && observation.State != "within_limit" && observation.State != "exhausted" {
			return nil, fmt.Errorf("goals: invalid budget observation state")
		}
		if observation.Unit != budget.Unit {
			observation.State = "unavailable"
			observation.Coverage = "unavailable"
			observation.Reason = "observed unit does not match selected budget"
		}
		if budget.Kind == seam.GoalBudgetSpend && observation.Basis != budget.Basis {
			observation.State = "unavailable"
			observation.Coverage = "unavailable"
			observation.Reason = "observed cost basis does not match selected budget"
		}
		if observation.State != "unavailable" {
			value, ok := new(big.Rat).SetString(valueOrEmpty(observation.ObservedValue))
			if !ok || value.Sign() < 0 || observation.Coverage != "complete" || (budget.Kind != seam.GoalBudgetSpend && value.Denom().Cmp(big.NewInt(1)) != 0) {
				observation.State = "unavailable"
				observation.Coverage = "partial"
				observation.Reason = "measurement does not cover the selected budget basis"
			} else if limit, ok := new(big.Rat).SetString(budget.Limit); !ok {
				observation.State = "unavailable"
			} else if value.Cmp(limit) >= 0 {
				observation.State = "exhausted"
			} else {
				observation.State = "within_limit"
			}
		}
		if observation.ObservedAt.IsZero() {
			observation.ObservedAt = at
		}
		result = append(result, observation)
		delete(byID, budget.BudgetID)
	}
	// An operator may remove a budget while its measurement is in flight.
	// Those observations do not select it again or invalidate the boundary.
	return result, nil
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func evaluateBudgets(selected []seam.GoalBudget, observed []seam.GoalBudgetObservation) (string, bool) {
	byID := map[seam.OpaqueID]seam.GoalBudgetObservation{}
	for _, b := range observed {
		byID[b.BudgetID] = b
	}
	unmeasured := ""
	for _, budget := range selected {
		observation, ok := byID[budget.BudgetID]
		if !ok || observation.State == "unavailable" || observation.ObservedValue == nil || observation.Coverage != "complete" {
			if unmeasured == "" {
				unmeasured = string(budget.BudgetID)
			}
			continue
		}
		if observation.State == "exhausted" {
			return "", true
		}
		if observation.State != "within_limit" || observation.Unit != budget.Unit {
			if unmeasured == "" {
				unmeasured = string(budget.BudgetID)
			}
			continue
		}
		limit, ok1 := new(big.Rat).SetString(budget.Limit)
		value, ok2 := new(big.Rat).SetString(*observation.ObservedValue)
		if !ok1 || !ok2 {
			if unmeasured == "" {
				unmeasured = string(budget.BudgetID)
			}
			continue
		}
		if value.Cmp(limit) >= 0 {
			return "", true
		}
	}
	return unmeasured, false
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
