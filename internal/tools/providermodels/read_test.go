package providermodels

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedConfig struct{ snapshot config.Snapshot }

func (f fixedConfig) Read(context.Context) (config.Snapshot, error) { return f.snapshot, nil }

type retainedCredential struct{}

func (retainedCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (retainedCredential) Generation() int64                       { return 5 }
func (retainedCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

func TestListReadsCanonicalRetainedRouteInventory(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "models.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range modeldiscovery.RouteMigration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var providerCalls int
	failDiscovery := false
	emptyDiscovery := false
	runtime := providerruntime.New(providerruntime.Options{})
	defer runtime.Close()
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: 3}
	candidate, err := runtime.PrepareRoutes(7, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: "account", RouteType: "route-type", CredentialReference: "credential",
		CredentialGeneration: 5, Credential: retainedCredential{},
		DiscoverModels: func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
			providerCalls++
			if failDiscovery {
				return seam.ProviderModelList{}, errors.New("controlled provider failure")
			}
			if emptyDiscovery {
				return seam.ProviderModelList{Models: []seam.ProviderModel{}}, nil
			}
			createdAt := time.Date(2026, time.October, 20, 0, 0, 0, 0, time.UTC)
			return seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "future-model", Line: "new-line", CreatedAt: &createdAt,
				Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Default: "native-new"}}}}}, nil
		},
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if state, err := runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil || state != providerruntime.Committed {
		t.Fatalf("activate controlled route: %s %v", state, err)
	}
	inventory := modeldiscovery.New(db, runtime, nil)
	route := modeldiscovery.RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", RouteGeneration: 3, CredentialReference: "credential"}
	if observed, err := inventory.RefreshRoute(ctx, 7, route); err != nil || observed.Outcome != modeldiscovery.Success {
		t.Fatalf("controlled discovery did not retain observation: %+v %v", observed, err)
	}
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "account", VendorID: "vendor", Label: "Work", Shortname: "work", Enabled: true}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: "route-type", CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Label: "API", Enabled: true}}}
	reader := fixedConfig{config.Snapshot{Revision: 7, Config: config.Config{Providers: &config.ProviderState{Desired: desired, RouteGenerations: map[string]int{"route": 3}}}}}
	result, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{FullDetail: true})
	if err != nil || len(result.Accounts) != 1 || len(result.Accounts[0].Routes) != 1 {
		t.Fatalf("model inventory list failed: %+v %v", result, err)
	}
	listed := result.Accounts[0].Routes[0].Listing
	if listed.Status != "current" || listed.ObservationID == "" || listed.ObservedAt == nil || listed.Cause != "inventory_observed" || len(listed.Models) != 1 {
		t.Fatalf("retained listing status or row missing: %+v", listed)
	}
	model := listed.Models[0]
	if model.ID != "future-model" || model.Line != "new-line" || model.CreatedAt == nil || !model.CreatedAt.Equal(time.Date(2026, time.October, 20, 0, 0, 0, 0, time.UTC)) || model.Capabilities == nil || model.Capabilities.Effort.Default != "native-new" || len(model.RouteModelChoices) != 1 {
		t.Fatalf("canonical model facts/child coordinate lost: %+v", model)
	}
	choice := model.RouteModelChoices[0]
	if choice.AccountID != "account" || choice.RouteInstanceID != "route" || choice.VendorModelID != "future-model" || choice.BillingLaneID != "payer" || choice.ExecutionMode != seam.ExecutionModeOrdinary {
		t.Fatalf("child route_model coordinate incomplete: %+v", choice)
	}
	choiceJSON, err := json.Marshal(choice)
	if err != nil {
		t.Fatal(err)
	}
	var choiceFields map[string]json.RawMessage
	if err := json.Unmarshal(choiceJSON, &choiceFields); err != nil || len(choiceFields) != 6 || choiceFields["credential_generation"] != nil || choiceFields["route_generation"] != nil || choiceFields["observation_id"] != nil {
		t.Fatalf("stable child choice invented observation/runtime provenance: %s err=%v", choiceJSON, err)
	}
	if providerCalls != 1 {
		t.Fatalf("listing unexpectedly contacted provider: calls=%d", providerCalls)
	}
	compact, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{Purpose: "audio"})
	if err != nil {
		t.Fatal(err)
	}
	compactListing := compact.Accounts[0].Routes[0].Listing
	if compact.TotalModels != 1 || compact.Limit != defaultPageSize || compact.PurposeUnknownMatch != "include" || len(compactListing.Models) != 1 || compactListing.Models[0].Capabilities != nil || compactListing.Models[0].CreatedAt != nil || len(compactListing.Models[0].RouteModelChoices) != 1 {
		t.Fatalf("compact page lost model/route choice or exposed detail: %+v", compact)
	}
	excluded, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{Purpose: "audio", PurposeUnknownMatch: "exclude"})
	if err != nil || excluded.TotalModels != 0 {
		t.Fatalf("explicit unknown-purpose exclusion failed: %+v %v", excluded, err)
	}
	filtered, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{Vendor: "not-this-vendor"})
	if err != nil || filtered.TotalModels != 0 {
		t.Fatalf("vendor filter was not applied: %+v %v", filtered, err)
	}

	// A later retained failed attempt makes the same successful inventory stale;
	// the row remains visible while the complete child choice is withheld.
	failDiscovery = true
	if _, refreshErr := inventory.RefreshRoute(ctx, 7, route); refreshErr == nil {
		t.Fatal("controlled provider failure was not retained")
	}
	staleResult, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{FullDetail: true})
	if err != nil {
		t.Fatal(err)
	}
	stale := staleResult.Accounts[0].Routes[0].Listing
	if stale.Status != "stale" || stale.LatestOutcome != modeldiscovery.Failed || len(stale.Models) != 1 || len(stale.Models[0].RouteModelChoices) != 1 || providerCalls != 2 {
		t.Fatalf("failed refresh lost advisory rows or actionable stable choices: %+v calls=%d", stale, providerCalls)
	}

	failDiscovery, emptyDiscovery = false, true
	if observed, refreshErr := inventory.RefreshRoute(ctx, 7, route); refreshErr != nil || observed.Outcome != modeldiscovery.Success || observed.ModelCount != 0 {
		t.Fatalf("controlled empty observation failed: %+v %v", observed, refreshErr)
	}
	emptyResult, err := list(ctx, Config{Providers: reader, Inventory: inventory}, listOptions{FullDetail: true})
	if err != nil || emptyResult.Accounts[0].Routes[0].Listing.Status != "empty" || len(emptyResult.Accounts[0].Routes[0].Listing.Models) != 0 {
		t.Fatalf("observed empty inventory was not distinct: %+v %v", emptyResult, err)
	}
	unavailableResult, err := list(ctx, Config{Providers: reader}, listOptions{})
	if err != nil || unavailableResult.Accounts[0].Routes[0].Listing.Status != "unavailable" || unavailableResult.Accounts[0].Routes[0].Listing.Cause != "inventory_authority_unavailable" {
		t.Fatalf("unavailable inventory was not explicit: %+v %v", unavailableResult, err)
	}
}
