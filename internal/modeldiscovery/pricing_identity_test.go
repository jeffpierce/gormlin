package modeldiscovery

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExactPricingIdentitiesMapsCanonicalProviderVendor(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "pricing-identities.db"))
	defer db.Close()
	installRouteTables(t, db)
	authority := New(db, nil, nil)
	now := time.Now().UTC()
	finished := now
	observation := RouteObservation{
		ID: "pricing-observation", StartedAt: now.Add(-time.Second), FinishedAt: &finished,
		ConfigurationRevision: 1, CredentialGeneration: 1, Outcome: Success,
		Cause: "inventory_observed", ModelCount: 1,
		Route: RouteCoordinate{AccountID: "account", RouteInstanceID: "route",
			RouteTypeID: "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES", RouteGeneration: 1,
			CredentialReference: "credential"},
	}
	sequence, err := authority.startRoute(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	models, err := validateModels(seam.ProviderModelList{Models: []seam.ProviderModel{{
		ID: "claude-haiku-5-5", DisplayName: "Claude Haiku 5.5",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := authority.finishRoute(ctx, sequence, observation, models); err != nil {
		t.Fatal(err)
	}

	for _, vendor := range []string{seam.PricingSourceAnthropic, seam.ProviderVendorAnthropic} {
		identities, err := authority.ExactPricingIdentities(ctx, vendor)
		if err != nil {
			t.Fatal(err)
		}
		if len(identities) != 1 {
			t.Fatalf("vendor %q identities = %d, want 1", vendor, len(identities))
		}
		got := identities[0]
		if got.VendorID != seam.PricingSourceAnthropic || got.VendorModelID != "claude-haiku-5-5" ||
			got.DisplayName != "Claude Haiku 5.5" || got.ObservationID != observation.ID {
			t.Fatalf("vendor %q identity = %+v", vendor, got)
		}
	}
	unknown, err := authority.ExactPricingIdentities(ctx, "VENDOR-UNKNOWN")
	if err != nil || len(unknown) != 0 {
		t.Fatalf("unknown vendor identities=%+v err=%v", unknown, err)
	}
}
