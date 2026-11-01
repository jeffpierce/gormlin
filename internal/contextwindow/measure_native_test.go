package contextwindow

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMeasureNativeWindowRequiresSameCurrentTurn(t *testing.T) {
	now := time.Now().UTC()
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "codex",
		RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 31, BillingLaneID: "lane", VendorModelID: "gpt-6-sol",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inventory"}
	used := int64(8100)
	session := &seam.ProviderSession{ProviderSessionID: "thread-a", ProviderTurnID: "turn-b"}
	view := seam.UsageAttemptView{LatestEvidenceID: "late-unpromoted-event", LastObservationID: "provider-event", Attribution: seam.UsageAttribution{
		AttemptID: "attempt", ConversationID: "conversation", AdmittedAt: now.Add(-time.Minute),
		SelectedRouteModel:    &seam.RouteModelCoordinate{RouteModelIntent: choice},
		SelectedBinding:       seam.RouteModelCoordinate{RouteModelIntent: choice}.BindingProjection(),
		CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration,
		ConfigRevision: seam.ConfigRevisionInt(31),
	}, FinishedAt: &now, ProviderSession: session, LastObservation: &seam.UsageObservation{
		Source: "codex.app-server.thread/tokenUsage/updated", Scope: "thread_cumulative", Complete: true,
		ProviderSession: session, ObservedAt: now, Last: &seam.UsageCounters{InputTokens: &used},
		RawFacts: json.RawMessage(`{"model_context_window":1000000}`),
	}}
	// The meter reads the durable JSON projection, including after restart.
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	target := Target{ConversationID: "conversation", RouteModel: &choice}
	got := Measure(context.Background(), attemptReader{view}, nil, target)
	if got.Status != "observed" || got.Reason != "last_native_turn" || got.MeasurementSource != seam.ContextMeasurementNativeProvider ||
		got.ProviderObservationID != "provider-event" || got.ProviderSessionID != "thread-a" || got.ProviderTurnID != "turn-b" ||
		got.AttemptID != "attempt" ||
		got.InputTokens == nil || *got.InputTokens != used || got.WindowTokens == nil || *got.WindowTokens != 1000000 ||
		got.UsableTokens == nil || *got.UsableTokens != 852000 || got.ReserveTokens == nil || *got.ReserveTokens != 148000 {
		t.Fatalf("matching native turn did not measure: %+v", got)
	}
	// Inventory provenance is intentionally absent after credential-generation
	// invalidation. The exact native usage event still carries its own identity.
	invalidated := view
	invalidated.Attribution.SelectedRouteModel = seam.CloneRouteModelCoordinate(view.Attribution.SelectedRouteModel)
	invalidated.Attribution.SelectedRouteModel.ObservationID = ""
	invalidated.Attribution.SelectedRouteModel.ObservationAt = time.Time{}
	invalidatedTarget := choice
	invalidatedTarget.ObservationID = "new-selection-inventory"
	measuredInvalidated := Measure(context.Background(), attemptReader{invalidated}, nil,
		Target{ConversationID: "conversation", RouteModel: &invalidatedTarget})
	if measuredInvalidated.Status != "observed" || measuredInvalidated.ObservationID != "" ||
		measuredInvalidated.RequestObservationID != "" || measuredInvalidated.ProviderObservationID != "provider-event" {
		t.Fatalf("native evidence depended on unavailable inventory provenance: %+v", measuredInvalidated)
	}
	missingEvent := view
	missingEvent.LastObservationID = ""
	if got := Measure(context.Background(), attemptReader{missingEvent}, nil, target); got.Status != "unavailable" {
		t.Fatalf("native measurement without retained provider event identity was accepted: %+v", got)
	}
	view.Attribution.ReplyMaxTokens = 200000
	configuredView := view
	configured := int64(200000)
	configuredView.Attribution.ContextWindowTokens = &configured
	configuredView.Attribution.ReplyMaxTokens = 0
	configuredMeasurement := Measure(context.Background(), attemptReader{configuredView}, nil, target)
	if configuredMeasurement.WindowTokens == nil || *configuredMeasurement.WindowTokens != 1000000 ||
		configuredMeasurement.ConfiguredWindowTokens == nil || *configuredMeasurement.ConfiguredWindowTokens != configured ||
		configuredMeasurement.UsableTokens == nil || *configuredMeasurement.UsableTokens != 132000 {
		t.Fatalf("configured budget replaced provider facts or failed to constrain usable space: %+v", configuredMeasurement)
	}
	withReplyReserve := Measure(context.Background(), attemptReader{view}, nil, target)
	if withReplyReserve.UsableTokens == nil || *withReplyReserve.UsableTokens != 800000 ||
		withReplyReserve.ReserveTokens == nil || *withReplyReserve.ReserveTokens != 200000 {
		t.Fatalf("reply maximum was not included in usable budget: %+v", withReplyReserve)
	}
	badTurn := view
	badTurn.LastObservation = cloneObservation(view.LastObservation)
	badTurn.LastObservation.ProviderSession = &seam.ProviderSession{ProviderSessionID: "thread-a", ProviderTurnID: "older-turn"}
	if got := Measure(context.Background(), attemptReader{badTurn}, nil, target); got.Status != "unavailable" {
		t.Fatalf("different turn supplied a denominator: %+v", got)
	}
	missing := view
	missing.LastObservation = cloneObservation(view.LastObservation)
	missing.LastObservation.RawFacts = json.RawMessage(`{}`)
	if got := Measure(context.Background(), attemptReader{missing}, nil, target); got.Status != "observed" ||
		got.WindowSource != seam.ContextWindowSourceGormlinDefault || got.WindowSourceReason != "native_turn_window_unavailable" {
		t.Fatalf("absent provider window did not fall back to the default window: %+v", got)
	}
	zero := view
	zero.LastObservation = cloneObservation(view.LastObservation)
	zero.LastObservation.RawFacts = json.RawMessage(`{"model_context_window":0}`)
	if got := Measure(context.Background(), attemptReader{zero}, nil, target); got.Status != "observed" ||
		got.WindowSource != seam.ContextWindowSourceGormlinDefault || *got.WindowTokens != 200_000 {
		t.Fatalf("zero provider window was used instead of the default window: %+v", got)
	}
	refreshed := choice
	refreshed.ConfigurationRevision++
	refreshed.RouteGeneration++
	refreshed.CredentialGeneration++
	if got := Measure(context.Background(), attemptReader{view}, nil, Target{ConversationID: "conversation", RouteModel: &refreshed}); got.Status != "observed" || got.Reason != "last_native_turn_historical" || got.WindowTokens == nil || *got.WindowTokens != 1000000 {
		t.Fatalf("self-contained historical native event was lost after generation refresh: %+v", got)
	}
	changedModel := refreshed
	changedModel.VendorModelID = "other-model"
	if got := Measure(context.Background(), attemptReader{view}, nil, Target{ConversationID: "conversation", RouteModel: &changedModel}); got.Status != "unavailable" {
		t.Fatalf("different model inherited a historical native meter: %+v", got)
	}
	changedCredential := refreshed
	changedCredential.CredentialReference = "other-reference"
	if got := Measure(context.Background(), attemptReader{view}, nil, Target{ConversationID: "conversation", RouteModel: &changedCredential}); got.Status != "unavailable" {
		t.Fatalf("different credential reference inherited a native meter: %+v", got)
	}
}

func cloneObservation(o *seam.UsageObservation) *seam.UsageObservation {
	copy := *o
	return &copy
}
