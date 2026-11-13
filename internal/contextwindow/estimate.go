package contextwindow

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// estimateLookback bounds how many recent attempts are searched for a
// complete input count when the latest attempt cannot be measured exactly.
const estimateLookback = 6

// estimateAcrossModels turns three specific gaps into a labelled estimate:
// the latest attempt used a different route/model, reported no complete input
// count, or is still running with no earlier request on this target measured.
// Occupancy is the newest complete request_cumulative input count
// in the conversation (any model); the window is the TARGET model's window
// from the shared resolution order, or the window the latest attempt on that
// route model reported it ran with (latestReportedWindow). Anything else stays
// the original unmeasured reading.
func estimateAcrossModels(ctx context.Context, reader seam.UsageContextReader, inventory Inventory,
	target Target, unmeasured seam.ContextWindowMeasurement, latest *seam.UsageAttemptView) seam.ContextWindowMeasurement {
	reason := ""
	switch unmeasured.Reason {
	case "selected_route_model_mismatch":
		reason = "cross_model_estimate"
	case "request_usage_unavailable":
		reason = "previous_request_estimate"
	case "request_in_progress":
		reason = "in_progress_estimate"
	default:
		return unmeasured
	}
	recent, ok := reader.(seam.UsageRecentContextReader)
	// An unverified or incomplete target is estimated like any other: its window
	// comes from the shared order under selectedModelWindow's named reason.
	if !ok || target.RouteModel == nil {
		return unmeasured
	}
	views, err := recent.RecentConversationAttempts(ctx, target.ConversationID, estimateLookback)
	if err != nil {
		return unmeasured
	}
	reportedEvidence := latestReportedWindowEvidence(target, latest, views)
	reported := reportedEvidence.window
	for i := range views {
		view := &views[i]
		obs := view.LastObservation
		if view.Attribution.ConversationID != target.ConversationID || obs == nil || obs.Scope != "request_cumulative" ||
			!obs.Complete || obs.Counters.InputTokens == nil || *obs.Counters.InputTokens < 0 || obs.ObservedAt.IsZero() {
			continue
		}
		choice := *target.RouteModel
		var inventoryLimit int64
		var observationID seam.OpaqueID
		evidence, missing := selectedModelWindow(ctx, inventory, choice)
		if missing == "" {
			inventoryLimit, observationID = evidence.InputTokenLimit, evidence.ObservationID
		}
		a, used, observed := view.Attribution, *obs.Counters.InputTokens, obs.ObservedAt
		window := budgetWindow(choice.RouteTypeID, choice.VendorModelID, inventoryLimit,
			seam.ContextWindowSourceRouteInventory, missing, a)
		if reported > 0 {
			window = budgetWindow(choice.RouteTypeID, choice.VendorModelID, reported,
				seam.ContextWindowSourceNativeProvider, "", a)
			window = applyRequestWindowEvidence(window, reportedEvidence)
		}
		usable, reserve := attemptBudget(a, window.Tokens)
		m := seam.ContextWindowMeasurement{Status: "estimated", Reason: reason,
			MeasurementSource: seam.ContextMeasurementConversationEstimate, ConversationID: target.ConversationID,
			InputTokens: &used, ConfiguredWindowTokens: a.ContextWindowTokens,
			UsableTokens: usable, ReserveTokens: &reserve, AttemptID: a.AttemptID,
			ModelID: choice.VendorModelID, ObservedAt: &observed}
		if window.Source == seam.ContextWindowSourceRouteInventory {
			m.ObservationID, m.WindowObservedAt = observationID, evidence.ObservedAt
		}
		window.Apply(&m)
		return m
	}
	return unmeasured
}
