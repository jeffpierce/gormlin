package usage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextWindowRetainsEarlierSameOperationLimitWithoutReplacingLatestUsage(t *testing.T) {
	ctx := context.Background()
	db, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)
	base := time.Now().UTC().Truncate(time.Second)
	inventoryAt := base.Add(-time.Minute)
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic", RouteGeneration: 18,
		CredentialReference: "credential", CredentialGeneration: 18, ConfigurationRevision: 39,
		BillingLaneID: "payer", VendorModelID: "claude-haiku-5-5", ExecutionMode: seam.ExecutionModeOrdinary,
		ObservationID: "inventory-9fac"}, ObservationAt: inventoryAt,
		ObservationProvenance: seam.RouteModelObservationRetained}
	makeAttempt := func(id, operation string, offset time.Duration, model string, window bool) seam.UsageAttribution {
		t.Helper()
		selected := choice
		selected.VendorModelID = model
		a := seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(operation),
			ConversationID: "conversation", SelectedRouteModel: &selected, SelectedBinding: selected.BindingProjection(),
			ConfigRevision: seam.ConfigRevisionInt(39), AdmittedAt: base.Add(offset), ReplyMaxTokens: 65536,
			Metadata: seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "subscription"}}
		if window {
			// Legacy rows have no window timestamp. Only this exact coordinate's
			// retained observation time may supply it after restart.
			a.ModelWindow = &seam.UsageModelWindow{ObservationID: selected.ObservationID,
				VendorModelID: model, InputTokenLimit: 1000000}
		}
		if err := store.BeginAttempt(ctx, a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	makeAttempt("window-round", "operation", 0, choice.VendorModelID, true)
	makeAttempt("wrong-model", "operation", time.Second, "different-model", true)
	makeAttempt("different-operation", "other-op", 2*time.Second, choice.VendorModelID, true)
	latest := makeAttempt("latest-round", "operation", 3*time.Second, choice.VendorModelID, false)
	used, finished := int64(58565), base.Add(4*time.Second)
	if err := store.MarkEffect(ctx, latest.AttemptID, seam.UsageEffect{ObservedAt: latest.AdmittedAt}); err != nil {
		t.Fatal(err)
	}
	if err := store.Observe(ctx, latest.AttemptID, seam.UsageObservation{Source: "anthropic", Scope: "request_cumulative",
		ObservedAt: finished, Complete: true, Counters: seam.UsageCounters{InputTokens: &used}}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishAttempt(ctx, latest.AttemptID, seam.UsageAttemptResult{Outcome: "completed", FinishedAt: finished}); err != nil {
		t.Fatal(err)
	}
	// Cross a new Store instance and refresh every incidental picker coordinate.
	store = NewStore(db, nil)
	current := choice.RouteModelIntent
	current.RouteGeneration, current.CredentialGeneration, current.ConfigurationRevision = 19, 19, 41
	current.CredentialReference, current.ObservationID = "rotated-credential", "refreshed-inventory"
	got := contextwindow.Measure(ctx, store, nil, contextwindow.Target{ConversationID: "conversation", RouteModel: &current})
	if got.Status != "observed" || got.Reason != "last_provider_request_retained_window" ||
		got.InputTokens == nil || *got.InputTokens != 58565 || got.WindowTokens == nil || *got.WindowTokens != 1000000 ||
		got.UsableTokens == nil || *got.UsableTokens != 852000 || got.AttemptID != latest.AttemptID ||
		got.WindowAttemptID != "window-round" || got.ObservationID != choice.ObservationID ||
		got.WindowObservedAt == nil || !got.WindowObservedAt.Equal(inventoryAt) ||
		got.ObservedAt == nil || !got.ObservedAt.Equal(finished) {
		t.Fatalf("same-operation cold join lost independent evidence: %+v", got)
	}
	persisted, err := store.LatestConversationAttempt(ctx, "conversation")
	if err != nil || persisted.Attribution.ModelWindow != nil {
		t.Fatalf("readback rewrote latest attribution: %+v %v", persisted, err)
	}
	current.BillingLaneID = "different-payer"
	// Another payer may only be estimated, never observed, and never inherits
	// this selection's retained window evidence.
	if got := contextwindow.Measure(ctx, store, nil, contextwindow.Target{ConversationID: "conversation", RouteModel: &current}); got.Status == "observed" ||
		got.WindowAttemptID != "" || got.ObservationID != "" || got.WindowSource == seam.ContextWindowSourceRouteInventory {
		t.Fatalf("different logical selection reused context: %+v", got)
	}
	makeAttempt("future-window", "operation", 5*time.Second, choice.VendorModelID, true)
	source, err := store.RetainedOperationModelWindow(ctx, latest)
	if err != nil || source == nil || source.Attribution.AttemptID != "window-round" {
		t.Fatalf("earlier evidence crossed operation/model/time scope: %+v %v", source, err)
	}
}
