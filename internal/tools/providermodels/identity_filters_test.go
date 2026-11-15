package providermodels

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
	"time"
)

type inventoryConfig struct{ snapshot config.Snapshot }

func (c inventoryConfig) Read(context.Context) (config.Snapshot, error) { return c.snapshot, nil }
func TestInventoryAlternativeIdentityFilters(t *testing.T) {
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "account-unique", Label: "Friendly payer", Shortname: "shortcut", VendorID: "vendor"}}, Routes: []providerconfig.Route{{ID: "route-unique", AccountID: "account-unique", TypeID: "type-special", Label: "Friendly endpoint"}}}
	cfg := Config{Providers: inventoryConfig{config.Snapshot{Config: config.Config{Providers: &config.ProviderState{Desired: desired}}}}}
	for _, account := range []string{"", "ACCOUNT-UNIQUE", "payer", "shortcut"} {
		for _, route := range []string{"", "ROUTE-UNIQUE", "type-special", "endpoint"} {
			out, err := list(context.Background(), cfg, listOptions{Account: account, Route: route, Vendor: "vendor"})
			if err != nil || routeCount(out.Accounts) != 1 {
				t.Fatalf("account %q route %q: %+v %v", account, route, out, err)
			}
			if out.Accounts[0].Routes[0].Listing.Cause != "inventory_authority_unavailable" {
				t.Fatal("observation status lost")
			}
		}
	}
	for _, options := range []listOptions{{Account: "missing"}, {Route: "missing"}, {Vendor: "missing"}} {
		out, err := list(context.Background(), cfg, options)
		if err != nil || routeCount(out.Accounts) != 0 {
			t.Fatalf("filter leaked: %+v %v", out, err)
		}
	}
}

type retainedInventory struct{}

func (retainedInventory) ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error) {
	at := time.Unix(1, 0)
	return modeldiscovery.RouteSnapshot{Stale: true, LastSuccess: &modeldiscovery.RouteObservation{ID: "observation", FinishedAt: &at, Models: []seam.ProviderModel{{ID: "model-a"}, {ID: "model-b"}}}}, nil
}
func TestInventoryFilteredPaginationPreservesChoices(t *testing.T) {
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "account-unique", Label: "payer", Shortname: "shortcut", VendorID: "vendor", Enabled: true}}, Routes: []providerconfig.Route{{ID: "route-unique", AccountID: "account-unique", TypeID: "type-special", Label: "endpoint", Enabled: true, BillingLaneID: "payer", Modes: []seam.ExecutionMode{"native"}}}}
	cfg := Config{Providers: inventoryConfig{config.Snapshot{Config: config.Config{Providers: &config.ProviderState{Desired: desired}}}}, Inventory: retainedInventory{}}
	for offset := 0; offset < 2; offset++ {
		out, err := list(context.Background(), cfg, listOptions{Account: "account-unique", Route: "endpoint", Offset: offset, Limit: 1})
		if err != nil || out.TotalModels != 2 || routeCount(out.Accounts) != 1 {
			t.Fatalf("page: %+v %v", out, err)
		}
		listing := out.Accounts[0].Routes[0].Listing
		if listing.Status != "stale" || listing.ObservationProvenance != "retained" || len(listing.Models) != 1 || len(listing.Models[0].RouteModelChoices) != 1 {
			t.Fatalf("lost observation or choices: %+v", listing)
		}
		choice := listing.Models[0].RouteModelChoices[0]
		if choice.AccountID != "account-unique" || choice.RouteInstanceID != "route-unique" || choice.BillingLaneID != "payer" {
			t.Fatalf("wrong choice: %+v", choice)
		}
		if offset == 0 && (out.NextOffset == nil || *out.NextOffset != 1) || offset == 1 && out.NextOffset != nil {
			t.Fatal("wrong continuation")
		}
	}
	out, err := list(context.Background(), cfg, listOptions{Account: "shortcut", Route: "type-special", Model: "model-b"})
	if err != nil || out.TotalModels != 1 {
		t.Fatalf("model filter: %+v %v", out, err)
	}
}
