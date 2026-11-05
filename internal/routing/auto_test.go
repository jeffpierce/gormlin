package routing

import (
	"testing"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Auto must never change account, route, credential reference, payer or mode:
// every member is the chosen account route with only the model set.
func TestBuildAutoStaysOnTheChosenAccountRoute(t *testing.T) {
	route := seam.RouteModelIntent{AccountID: "acct-synthetic", RouteInstanceID: "route-synthetic", RouteTypeID: "RT-SYNTHETIC",
		RouteGeneration: 2, CredentialReference: "cred-synthetic", CredentialGeneration: 3, ConfigurationRevision: 9,
		BillingLaneID: "lane-synthetic", ExecutionMode: seam.ExecutionModeOrdinary, PoolID: seam.AutoPoolID}
	table, err := catalog.ModelTiers()
	if err != nil {
		t.Fatal(err)
	}
	models := []seam.ProviderModel{{ID: "synthetic-untiered"}}
	for _, row := range table {
		models = append(models, seam.ProviderModel{ID: row.ID})
	}
	// The later listing row wins: Gormlin marked this one unavailable on the route.
	models = append(models, seam.ProviderModel{ID: table[1].ID, UnavailableReason: "gormlin: synthetic_mark"})
	view := BuildAuto(route, "obs-synthetic", models)
	if view.Cause != "" || len(view.Pool.Members) != 3 || view.Pool.ID != AutoPoolID || view.Pool.FallbackEnabled() {
		t.Fatalf("view = %+v, want three members, no fallback", view)
	}
	seen := map[PoolTier]bool{}
	for _, member := range view.Pool.Members {
		want := route
		want.PoolID, want.VendorModelID, want.ObservationID = "", member.Route.VendorModelID, "obs-synthetic"
		if member.Route != want {
			t.Fatalf("member route = %+v, want the chosen account route %+v", member.Route, want)
		}
		row, ok, _ := catalog.ModelTierFor(member.Route.VendorModelID)
		if !ok || PoolTier(row.Tier) != member.Tier || seen[member.Tier] || member.Effort != EffortAuto {
			t.Fatalf("member %+v: tier must come from the table, once per tier", member)
		}
		seen[member.Tier] = true
	}
	excluded := map[string]string{}
	for _, item := range view.Excluded {
		excluded[item.ModelID] = item.Reason
	}
	if excluded["synthetic-untiered"] != ExcludedNoTier || excluded[table[1].ID] != ExcludedUnavailable+": gormlin: synthetic_mark" {
		t.Fatalf("excluded = %v", excluded)
	}
}

func TestBuildAutoWithNoTieredModelSaysWhy(t *testing.T) {
	view := BuildAuto(seam.RouteModelIntent{PoolID: seam.AutoPoolID}, "", []seam.ProviderModel{{ID: "synthetic-untiered"}})
	if len(view.Pool.Members) != 0 || view.Cause != AutoCauseNoTieredModels || view.Unavailable == "" {
		t.Fatalf("view = %+v, want no members and the exact reason", view)
	}
}
