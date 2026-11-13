package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A request sent on a model ID the list had not confirmed is still that
// model's request: the meter measures it and names why its window is not the
// listed one, instead of claiming a different model or account was used.
func TestMeasureUnverifiedChoiceIsTheSameModel(t *testing.T) {
	ctx := context.Background()
	verified := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic",
		RouteGeneration: 3, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 40, BillingLaneID: "lane", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inventory"}
	unverified := verified
	unverified.ExplicitUnverified, unverified.ObservationID = true, ""
	used, listed := int64(23456), int64(1000000)
	stamp := time.Now().UTC()
	view := seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: "attempt", ConversationID: "conversation",
		SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: unverified},
		SelectedBinding:    seam.RouteModelCoordinate{RouteModelIntent: unverified}.BindingProjection()},
		FinishedAt: &stamp, LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: true,
			Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: stamp}}
	listing := &modeldiscovery.RouteObservation{ID: "inventory", CredentialGeneration: 2, FinishedAt: &stamp,
		Outcome: modeldiscovery.Success, Models: []seam.ProviderModel{{ID: verified.VendorModelID, InputTokenLimit: &listed}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true, LatestAttempt: listing, LastSuccess: listing}}
	measure := func(choice seam.RouteModelIntent) seam.ContextWindowMeasurement {
		return Measure(ctx, attemptReader{view}, inventory, Target{ConversationID: "conversation", RouteModel: &choice})
	}

	got := measure(unverified)
	if got.Status != "observed" || got.InputTokens == nil || *got.InputTokens != used || got.ModelID != verified.VendorModelID ||
		got.WindowSource != seam.ContextWindowSourceGormlinDefault || got.WindowSourceReason != "selected_route_model_unverified" {
		t.Fatalf("unverified choice was not measured as its own request: %+v", got)
	}
	incomplete := unverified
	incomplete.CredentialGeneration, incomplete.ConfigurationRevision = 0, 0
	if got := measure(incomplete); got.Status != "observed" || got.WindowSourceReason != "selected_route_model_unverified" {
		t.Fatalf("choice without send-time generations was not measured: %+v", got)
	}
	// Choosing the same model again from a confirmed list reads the listed window.
	if got := measure(verified); got.Status != "observed" || got.WindowSource != seam.ContextWindowSourceRouteInventory ||
		got.WindowTokens == nil || *got.WindowTokens != listed || got.ObservationID != "inventory" {
		t.Fatalf("verified choice of the same model did not measure with the listed window: %+v", got)
	}
	other := unverified
	other.VendorModelID = "claude-haiku-5-5"
	if got := measure(other); got.Status != "unavailable" || got.Reason != "selected_route_model_mismatch" {
		t.Fatalf("a different model reused this request's context: %+v", got)
	}
}
