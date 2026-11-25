package contextwindow

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// measureNativeTurn uses one Codex app-server usage event for both numerator
// and denominator. Native thread totals describe more than this request, so
// only the event's Last counters can represent this turn's context occupancy.
func measureNativeTurn(view *seam.UsageAttemptView, target Target) seam.ContextWindowMeasurement {
	unavailable := func(reason string) seam.ContextWindowMeasurement { return Unavailable(target.ConversationID, reason) }
	a, o := view.Attribution, view.LastObservation
	// The native turn reports its own window, so a choice without the host's
	// send-time generations still measures when it names this turn's model.
	if target.RouteModel == nil || a.SelectedRouteModel == nil ||
		a.SelectedBinding.ModelBindingID != "" ||
		!sameNativeSemanticTarget(a.SelectedRouteModel.RouteModelIntent, *target.RouteModel) {
		return unavailable("selected_route_model_mismatch")
	}
	if view.LastObservationID == "" {
		return unavailable("native_turn_observation_identity_unavailable")
	}
	if o.Source != "codex.app-server.thread/tokenUsage/updated" || !o.Complete ||
		o.ProviderSession == nil || view.ProviderSession == nil ||
		o.ProviderSession.ProviderSessionID == "" || o.ProviderSession.ProviderTurnID == "" ||
		o.ProviderSession.ProviderSessionID != view.ProviderSession.ProviderSessionID ||
		o.ProviderSession.ProviderTurnID != view.ProviderSession.ProviderTurnID ||
		(o.ProviderSession.ProviderGeneration != nil && view.ProviderSession.ProviderGeneration != nil &&
			*o.ProviderSession.ProviderGeneration != *view.ProviderSession.ProviderGeneration) ||
		// The event belongs to this request by its provider turn identity above,
		// not by comparing its clock with the admission's: a clock step back
		// between the two must not discard the turn's count.
		o.ObservedAt.IsZero() || o.Last == nil || o.Last.InputTokens == nil ||
		*o.Last.InputTokens < 0 {
		return unavailable("native_turn_usage_unavailable")
	}
	var facts struct {
		ModelContextWindow *int64 `json:"model_context_window"`
	}
	var reported int64
	missing := "native_turn_window_unavailable"
	if json.Unmarshal(o.RawFacts, &facts) == nil && facts.ModelContextWindow != nil && *facts.ModelContextWindow > 0 {
		reported, missing = *facts.ModelContextWindow, ""
	}
	// Codex reports its own window; when it does not, the shared order still
	// supplies one so native compaction is never disabled for want of a limit.
	window := budgetWindow(target.RouteModel.RouteTypeID, target.RouteModel.VendorModelID, reported,
		seam.ContextWindowSourceNativeProvider, missing, a)
	used := *o.Last.InputTokens
	usable, reserve := attemptBudget(a, window.Tokens)
	reason := "last_native_turn"
	if a.SelectedRouteModel.RouteModelIntent != *target.RouteModel {
		reason = "last_native_turn_historical"
	}
	m := seam.ContextWindowMeasurement{Status: "observed", Reason: reason,
		MeasurementSource: seam.ContextMeasurementNativeProvider,
		ConversationID:    target.ConversationID, InputTokens: &used, ConfiguredWindowTokens: a.ContextWindowTokens, UsableTokens: usable, ReserveTokens: &reserve,
		AttemptID: a.AttemptID, ProviderObservationID: view.LastObservationID,
		ProviderSessionID: o.ProviderSession.ProviderSessionID, ProviderTurnID: o.ProviderSession.ProviderTurnID,
		ObservationID: a.SelectedRouteModel.ObservationID, RequestObservationID: a.SelectedRouteModel.ObservationID,
		ModelID:    target.RouteModel.VendorModelID,
		ObservedAt: &o.ObservedAt}
	if reported > 0 {
		m.WindowEvidence = &seam.ContextWindowEvidence{ObservedTokens: &reported,
			ObservationSource: seam.ContextWindowObservationCodexNative, ObservedAt: &o.ObservedAt}
		m.WindowAttemptID, m.WindowObservedAt = a.AttemptID, &o.ObservedAt
	}
	window.Apply(&m)
	return m
}

func sameNativeSemanticTarget(previous, current seam.RouteModelIntent) bool {
	return previous.AccountID == current.AccountID && previous.RouteInstanceID == current.RouteInstanceID &&
		previous.RouteTypeID == current.RouteTypeID && previous.CredentialReference == current.CredentialReference &&
		previous.BillingLaneID == current.BillingLaneID && previous.VendorModelID == current.VendorModelID &&
		previous.ExecutionMode == current.ExecutionMode
}
