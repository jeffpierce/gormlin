package pricing

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestIdentityImprovementLinksOnlyAutomaticPartialEstimate(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "pricing.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range Migration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil, nil)
	oldSnapshot := testSnapshot("old-snapshot", "")
	newSnapshot := testSnapshot("new-snapshot", "model-observation")
	for _, snapshot := range []seam.PricingSnapshot{oldSnapshot, newSnapshot} {
		observed := snapshot.ObservedAt
		status := seam.PricingStatus{ObservationID: seam.NewOpaqueID(), VendorID: "anthropic", SourceURL: snapshot.SourceURL,
			State: "available", LastObservedAt: &observed, LastSuccessAt: &observed, SnapshotID: snapshot.SnapshotID}
		if err := store.saveSnapshot(ctx, snapshot, status); err != nil {
			t.Fatal(err)
		}
	}
	request := identityEstimateRequest()
	request.PricingSnapshotID = oldSnapshot.SnapshotID
	original, err := store.saveEstimate(ctx, request, &oldSnapshot, "", false, "")
	if err != nil || original.Coverage != "partial" {
		t.Fatalf("old estimate = %+v, err=%v", original, err)
	}
	corrected, changed, err := store.RecalculateIfIdentityImproved(ctx, original.EstimateID, newSnapshot.SnapshotID)
	if err != nil || !changed || corrected.Coverage != "complete" || corrected.OriginalEstimateID != original.EstimateID || corrected.SnapshotID != newSnapshot.SnapshotID {
		t.Fatalf("automatic correction = %+v, changed=%v, err=%v", corrected, changed, err)
	}
	repeated, changed, err := store.RecalculateIfIdentityImproved(ctx, original.EstimateID, newSnapshot.SnapshotID)
	if err != nil || !changed || repeated.EstimateID != corrected.EstimateID {
		t.Fatalf("repeated correction = %+v, changed=%v, err=%v", repeated, changed, err)
	}
	manual, err := store.saveEstimate(ctx, request, &oldSnapshot, original.EstimateID, true, "")
	if err != nil || manual.Coverage != "partial" {
		t.Fatalf("manual pinned estimate = %+v, err=%v", manual, err)
	}
	if _, changed, err := store.RecalculateIfIdentityImproved(ctx, manual.EstimateID, newSnapshot.SnapshotID); err != nil || changed {
		t.Fatalf("manual snapshot was auto-replaced: changed=%v err=%v", changed, err)
	}
}

func testSnapshot(id, observation string) seam.PricingSnapshot {
	observed := time.Now().UTC()
	identity := seam.PricingRate{VendorID: "anthropic", VendorModelID: "claude-haiku-5-5",
		ModelDisplayName: "Claude Haiku 5.5", ModelObservationID: seam.OpaqueID(observation),
		ServiceTier: "standard", ContextBand: "up_to_100,000", ContextMaxExclusive: intPtr(100001), Currency: "USD", Available: true}
	if observation == "" {
		identity.VendorModelID = ""
		identity.ModelDisplayName = "Claude Haiku 5.5"
	}
	input, output := identity, identity
	input.Category, input.PricePerMillion = "input", stringPtr("0.1")
	output.Category, output.PricePerMillion = "output", stringPtr("0.5")
	return seam.PricingSnapshot{SnapshotID: seam.OpaqueID(id), VendorID: "anthropic",
		SourceURL: anthropicSourceURL, ContentSHA256: id + "-hash", ObservedAt: observed,
		ParserVersion: parserVersion, CalculationVersion: seam.PricingCalculationV1,
		Currency: "USD", Rates: []seam.PricingRate{input, output}}
}

func identityEstimateRequest() seam.PricingEstimateRequest {
	return seam.PricingEstimateRequest{AttemptID: "attempt", MeasurementFingerprint: "measurement",
		AccountID: "account", RouteInstanceID: "route", VendorID: "anthropic", VendorModelID: "claude-haiku-5-5",
		Kind: seam.PricingAPIEquivalent, ServiceTier: "standard", UsageCoverage: "complete",
		Counters: seam.UsageCounters{InputTokens: intPtr(10), OutputTokens: intPtr(2),
			CacheReadTokens: intPtr(0), CacheWriteTokens: intPtr(0)},
		CacheWrite5mTokens: intPtr(0), CacheWrite1hTokens: intPtr(0)}
}
