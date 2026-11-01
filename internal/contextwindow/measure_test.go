package contextwindow

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type attemptReader struct{ view seam.UsageAttemptView }

func (r attemptReader) LatestConversationAttempt(context.Context, seam.OpaqueID) (*seam.UsageAttemptView, error) {
	return &r.view, nil
}

func TestMeasureReconcilesPersistedWindowOnlyForExactRouteModel(t *testing.T) {
	ctx := context.Background()
	old := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic",
		RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 31, BillingLaneID: "lane", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inventory-old"}
	used, window := int64(51435), int64(200000)
	stamp := time.Now().UTC()
	oldObservation := &modeldiscovery.RouteObservation{ID: old.ObservationID, CredentialGeneration: 2, FinishedAt: &stamp, Outcome: modeldiscovery.Success,
		Models: []seam.ProviderModel{{ID: old.VendorModelID, InputTokenLimit: &window}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true,
		LatestAttempt: oldObservation, LastSuccess: oldObservation}}
	windowEvidence, reason := ObserveModelWindow(ctx, inventory, seam.RouteModelCoordinate{RouteModelIntent: old, ObservationAt: stamp})
	if reason != "" || windowEvidence == nil || windowEvidence.InputTokenLimit != window {
		t.Fatalf("request-time window not observed: evidence=%+v reason=%q", windowEvidence, reason)
	}
	view := seam.UsageAttemptView{Attribution: seam.UsageAttribution{
		AttemptID: "attempt", ConversationID: "conversation", SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: old},
		SelectedBinding:       seam.RouteModelCoordinate{RouteModelIntent: old}.BindingProjection(),
		CredentialReferenceID: old.CredentialReference, CredentialGeneration: old.CredentialGeneration,
		ConfigRevision: seam.ConfigRevisionInt(31), ModelWindow: windowEvidence,
	}, FinishedAt: &stamp, LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: true,
		Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: stamp}}
	// Cross the same JSON boundary that survives a process restart.
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	selected := old
	selected.ObservationID = "inventory-new"
	selected.ConfigurationRevision = 32
	newObservation := &modeldiscovery.RouteObservation{ID: selected.ObservationID, CredentialGeneration: 2, Outcome: modeldiscovery.Success,
		Models: []seam.ProviderModel{{ID: selected.VendorModelID, InputTokenLimit: &window}}}
	inventory.snapshot.LatestAttempt, inventory.snapshot.LastSuccess = newObservation, newObservation
	target := Target{ConversationID: "conversation", RouteModel: &selected}
	measured := Measure(ctx, attemptReader{view}, inventory, target)
	if measured.Status != "observed" || measured.Reason != "last_provider_request_historical" ||
		measured.InputTokens == nil || *measured.InputTokens != used || measured.WindowTokens == nil || *measured.WindowTokens != window ||
		measured.RequestObservationID != old.ObservationID || measured.ObservationID != old.ObservationID {
		t.Fatalf("historical request evidence did not survive refresh: %+v", measured)
	}
	for name, mutate := range map[string]func(*seam.RouteModelIntent){
		"account":    func(choice *seam.RouteModelIntent) { choice.AccountID = "other-account" },
		"route":      func(choice *seam.RouteModelIntent) { choice.RouteInstanceID = "other-route" },
		"route type": func(choice *seam.RouteModelIntent) { choice.RouteTypeID = "other-type" },
		"payer":      func(choice *seam.RouteModelIntent) { choice.BillingLaneID = "other-lane" },
		"model":      func(choice *seam.RouteModelIntent) { choice.VendorModelID = "other-model" },
		"mode":       func(choice *seam.RouteModelIntent) { choice.ExecutionMode = seam.ExecutionModeNativeAgent },
	} {
		t.Run(name, func(t *testing.T) {
			changed := selected
			mutate(&changed)
			if got := Measure(ctx, attemptReader{view}, inventory, Target{ConversationID: "conversation", RouteModel: &changed}); got.Status != "unavailable" || got.Reason != "selected_route_model_mismatch" {
				t.Fatalf("changed %s reused request context: %+v", name, got)
			}
		})
	}
	for name, mutate := range map[string]func(*seam.RouteModelIntent){
		"route generation":      func(choice *seam.RouteModelIntent) { choice.RouteGeneration++ },
		"credential generation": func(choice *seam.RouteModelIntent) { choice.CredentialGeneration++ },
		"credential reference":  func(choice *seam.RouteModelIntent) { choice.CredentialReference = "other-credential" },
	} {
		t.Run(name+" preserves history", func(t *testing.T) {
			changed := selected
			mutate(&changed)
			got := Measure(ctx, attemptReader{view}, nil, Target{ConversationID: "conversation", RouteModel: &changed})
			if got.Status != "observed" || got.Reason != "last_provider_request_historical" ||
				got.WindowTokens == nil || *got.WindowTokens != window {
				t.Fatalf("historical request lost after %s refresh: %+v", name, got)
			}
		})
	}
	view.Attribution.ModelWindow = nil
	newObservation.FinishedAt = &stamp
	if got := Measure(ctx, attemptReader{view}, inventory, target); got.Status != "observed" || got.Reason != "last_provider_request_inventory_window" || got.ObservationID != selected.ObservationID {
		t.Fatalf("current verified inventory did not retain its independent provenance: %+v", got)
	}
	view.Attribution.ModelWindow = windowEvidence
	changedWindow := int64(250000)
	newObservation.Models[0].InputTokenLimit = &changedWindow
	if got := Measure(ctx, attemptReader{view}, inventory, target); got.Status != "observed" || got.Reason != "last_provider_request_historical" {
		t.Fatalf("changed window reused old measurement: %+v", got)
	}
}

type inventoryReader struct{ snapshot modeldiscovery.RouteSnapshot }

func (r inventoryReader) Read(context.Context, seam.BindingCoordinate) (modeldiscovery.Snapshot, error) {
	return modeldiscovery.Snapshot{}, nil
}
func (r inventoryReader) ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error) {
	return r.snapshot, nil
}

func TestMeasureRequiresExactRouteModelAndObservedLimit(t *testing.T) {
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic",
		RouteGeneration: 16, CredentialReference: "credential", CredentialGeneration: 1,
		ConfigurationRevision: 31, BillingLaneID: "lane", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inventory"}
	used, window := int64(13800), int64(1000000)
	finished := time.Now().UTC()
	view := seam.UsageAttemptView{Attribution: seam.UsageAttribution{
		AttemptID: "attempt", ConversationID: "conversation", SelectedBinding: seam.RouteModelCoordinate{RouteModelIntent: choice}.BindingProjection(),
		SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: choice}, CredentialReferenceID: choice.CredentialReference,
		CredentialGeneration: choice.CredentialGeneration, ConfigRevision: seam.ConfigRevisionInt(31),
	}, FinishedAt: &finished, LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: true,
		Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: finished}}
	observation := &modeldiscovery.RouteObservation{ID: "inventory", CredentialGeneration: 1, FinishedAt: &finished, Outcome: modeldiscovery.Success,
		Models: []seam.ProviderModel{{ID: "claude-opus-5-5", InputTokenLimit: &window}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true,
		LatestAttempt: observation, LastSuccess: observation}}
	target := Target{ConversationID: "conversation", RouteModel: &choice}
	measurement := Measure(context.Background(), attemptReader{view}, inventory, target)
	if measurement.Status != "observed" || measurement.InputTokens == nil || *measurement.InputTokens != used ||
		measurement.WindowTokens == nil || *measurement.WindowTokens != window || measurement.UsableTokens == nil || *measurement.UsableTokens != 852000 ||
		measurement.ReserveTokens == nil || *measurement.ReserveTokens != 148000 || measurement.ObservationID != "inventory" {
		t.Fatalf("exact context measurement missing: %+v", measurement)
	}
	// A reply maximum as large as the window is capped at half the window, so
	// automatic compaction keeps a budget; the raw provider window is kept.
	view.Attribution.ReplyMaxTokens = window
	capped := Measure(context.Background(), attemptReader{view}, inventory, Target{ConversationID: "conversation", RouteModel: &choice})
	if capped.Status != "observed" || capped.WindowTokens == nil || *capped.WindowTokens != window ||
		capped.UsableTokens == nil || *capped.UsableTokens != window/2 || capped.ReserveTokens == nil || *capped.ReserveTokens != window/2 {
		t.Fatalf("capped reserve lost usable context or raw provenance: %+v", capped)
	}
	changed := choice
	changed.RouteGeneration++
	target.RouteModel = &changed
	inventory.snapshot.Current = false
	if got := Measure(context.Background(), attemptReader{view}, inventory, target); got.Status != "observed" ||
		got.WindowSource != seam.ContextWindowSourceGormlinDefault || got.WindowSourceReason != "route_inventory_stale" ||
		got.ObservationID != "" {
		t.Fatalf("stale inventory supplied a window instead of the named fallback: %+v", got)
	}
	inventory.snapshot.Current = true
	target.RouteModel = &choice
	inventory.snapshot.LastSuccess.Models[0].InputTokenLimit = nil
	if got := Measure(context.Background(), attemptReader{view}, inventory, target); got.Status != "observed" ||
		got.WindowSource != seam.ContextWindowSourceGormlinDefault || got.WindowSourceReason != "model_input_limit_unavailable" {
		t.Fatalf("missing limit did not fall back to the default window: %+v", got)
	}
}
