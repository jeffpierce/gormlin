package goalruntime

import (
	"math"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func tokenBudgetObservation(budget seam.GoalBudget, ids, unallocated []seam.OpaqueID, views []seam.UsageAttemptView, readErr error, at time.Time) seam.GoalBudgetObservation {
	observation := seam.GoalBudgetObservation{BudgetID: budget.BudgetID, State: "unavailable", Unit: budget.Unit, Coverage: "unavailable", ObservedAt: at}
	if readErr != nil {
		observation.Reason = "usage authority read failed"
		return observation
	}
	if len(ids) == 0 {
		observation.Reason = "goal has no attributed usage attempts"
		return observation
	}
	byID := make(map[seam.OpaqueID]seam.UsageAttemptView, len(views))
	for _, view := range views {
		byID[view.Attribution.AttemptID] = view
	}
	var total int64
	hasTokens, complete := false, len(unallocated) == 0
	for _, id := range ids {
		view, ok := byID[id]
		if !ok {
			complete = false
			continue
		}
		count, known, full := attemptTokens(view)
		if !known {
			complete = false
			continue
		}
		if count > math.MaxInt64-total {
			observation.Reason = "attributed token total exceeds supported integer range"
			observation.Coverage = "unavailable"
			return observation
		}
		total += count
		hasTokens = true
		if !full {
			complete = false
		}
	}
	if len(byID) != len(ids) {
		complete = false
	}
	if len(unallocated) > 0 {
		complete = false
	}
	if hasTokens {
		value := strconv.FormatInt(total, 10)
		observation.ObservedValue = &value
	}
	if complete {
		observation.State, observation.Coverage = "within_limit", "complete"
		return observation
	}
	if hasTokens || len(views) > 0 || len(unallocated) > 0 {
		observation.Coverage = "partial"
	}
	switch {
	case len(unallocated) > 0:
		observation.Reason = "some usage attempts remain explicitly unallocated"
	case len(byID) < len(ids):
		observation.Reason = "some attributed usage attempts are unavailable"
	case !hasTokens:
		observation.Reason = "no usable token counters were observed"
	default:
		observation.Reason = "attributed usage coverage is partial"
	}
	return observation
}

func attemptTokens(view seam.UsageAttemptView) (int64, bool, bool) {
	if view.NoEffectQualified {
		return 0, true, true
	}
	if view.Counters.TotalTokens != nil {
		if *view.Counters.TotalTokens < 0 {
			return 0, false, false
		}
		return *view.Counters.TotalTokens, true, view.Coverage == "complete"
	}
	var total int64
	known := false
	for _, value := range []*int64{view.Counters.InputTokens, view.Counters.OutputTokens} {
		if value == nil {
			continue
		}
		if *value < 0 || *value > math.MaxInt64-total {
			return 0, false, false
		}
		total += *value
		known = true
	}
	return total, known, false
}
