package modeldiscovery

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeTestCredential struct{}

func (routeTestCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (routeTestCredential) Generation() int64                       { return 5 }
func (routeTestCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

func routeTestLedger(t *testing.T, path string) *ledger.Ledger {
	t.Helper()
	db, err := ledger.Open(context.Background(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func installRouteTables(t *testing.T, db *ledger.Ledger) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range RouteMigration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func activeRouteRuntime(t *testing.T, discover func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)) *providerruntime.Registry {
	return activeRouteRuntimeAt(t, 7, discover)
}

func activeRouteRuntimeAt(t *testing.T, revision uint64, discover func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)) *providerruntime.Registry {
	t.Helper()
	ctx := context.Background()
	runtime := providerruntime.New(providerruntime.Options{})
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: 3}
	candidate, err := runtime.PrepareRoutes(revision, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: "account", RouteType: "route-type", CredentialReference: "credential",
		CredentialGeneration: 5, Credential: routeTestCredential{}, DiscoverModels: discover,
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if state, err := runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil || state != providerruntime.Committed {
		t.Fatalf("activate route: state=%s err=%v", state, err)
	}
	return runtime
}

func TestRouteInventoryDurableEmptyFailureAndRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "inventory.db")
	db := routeTestLedger(t, path)
	installRouteTables(t, db)
	mode := "empty"
	providerCalls := 0
	runtime := activeRouteRuntime(t, func(_ context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
		if credential.ReferenceID() != "credential" || credential.Generation() != 5 {
			t.Fatal("discovery used another credential")
		}
		providerCalls++
		if mode == "failure" {
			return seam.ProviderModelList{}, errors.New("provider unavailable")
		}
		return seam.ProviderModelList{Models: []seam.ProviderModel{}}, nil
	})
	defer runtime.Close()
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "credential"}
	a := New(db, runtime, nil)
	if before, err := a.ReadRoute(ctx, 7, route); err != nil || !before.Current || !before.Stale || before.LatestAttempt != nil {
		t.Fatalf("unobserved route: %+v, %v", before, err)
	}
	observed, err := a.RefreshRoute(ctx, 7, route)
	if err != nil || observed.Outcome != Success || observed.ModelCount != 0 || observed.CredentialGeneration != 5 {
		t.Fatalf("empty inventory observation: %+v, %v", observed, err)
	}
	current, err := a.ReadRoute(ctx, 7, route)
	if err != nil || !current.Current || current.Stale || current.LastSuccess == nil || current.LastSuccess.Models == nil || len(current.LastSuccess.Models) != 0 {
		t.Fatalf("observed empty inventory lost: %+v, %v", current, err)
	}
	mode = "failure"
	if failed, err := a.RefreshRoute(ctx, 7, route); err == nil || failed.Outcome != Failed {
		t.Fatalf("failed observation: %+v, %v", failed, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = routeTestLedger(t, path)
	defer db.Close()
	reopened := New(db, runtime, nil)
	after, err := reopened.ReadRoute(ctx, 7, route)
	if err != nil || !after.Current || !after.Stale || after.LatestAttempt == nil || after.LatestAttempt.Outcome != Failed ||
		after.LastSuccess == nil || after.LastSuccess.Outcome != Success || after.LastSuccess.ModelCount != 0 || providerCalls != 2 {
		t.Fatalf("restart did not retain failure and last empty success: %+v, calls=%d err=%v", after, providerCalls, err)
	}
	stale, err := reopened.ReadRoute(ctx, 8, route)
	if err != nil || stale.Current || !stale.Stale || stale.LastSuccess == nil || stale.LastSuccess.Outcome != Success {
		t.Fatalf("wrong configuration revision read current inventory: %+v, %v", stale, err)
	}
}

func TestRouteInventoryCarriesAcrossRevisionAndRejectsDifferentGeneration(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "revision-carry.db"))
	defer db.Close()
	installRouteTables(t, db)
	providerCalls := 0
	inputLimit := int64(1048576)
	discover := func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
		providerCalls++
		return seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "gemini-3.8-flash", InputTokenLimit: &inputLimit}}}, nil
	}
	runtime13 := activeRouteRuntimeAt(t, 13, discover)
	defer runtime13.Close()
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "credential"}
	a := New(db, runtime13, nil)
	observed, err := a.RefreshRoute(ctx, 13, route)
	if err != nil || observed.Outcome != Success || observed.ConfigurationRevision != 13 || providerCalls != 1 {
		t.Fatalf("revision 13 inventory observation failed: %+v, calls=%d err=%v", observed, providerCalls, err)
	}
	runtime13.Close()
	runtime17 := activeRouteRuntimeAt(t, 17, discover)
	defer runtime17.Close()
	a = New(db, runtime17, nil)
	snapshot, err := a.ReadRoute(ctx, 17, route)
	if err != nil || !snapshot.Current || snapshot.Stale || snapshot.LastSuccess == nil ||
		snapshot.LastSuccess.ConfigurationRevision != 13 || snapshot.LastSuccess.Models[0].ID != "gemini-3.8-flash" ||
		snapshot.LastSuccess.Models[0].InputTokenLimit == nil || *snapshot.LastSuccess.Models[0].InputTokenLimit != inputLimit {
		t.Fatalf("revision 13 inventory did not qualify at revision 17: %+v, %v", snapshot, err)
	}
	historical, err := a.ReadRoute(ctx, 13, route)
	if err != nil || !historical.Current || historical.Stale || historical.LastSuccess == nil ||
		historical.LastSuccess.ConfigurationRevision != 13 {
		t.Fatalf("historical reader could not lease the unchanged active route: %+v, %v", historical, err)
	}
	wrongGeneration := route
	wrongGeneration.RouteGeneration++
	rejected, err := a.ReadRoute(ctx, 17, wrongGeneration)
	if err != nil || rejected.Current || !rejected.Stale || rejected.LatestAttempt != nil || rejected.LastSuccess != nil {
		t.Fatalf("inventory crossed route generation: %+v, %v", rejected, err)
	}
	if providerCalls != 1 {
		t.Fatalf("reads triggered another provider listing: calls=%d", providerCalls)
	}
}

func TestRouteInventoryRefusesWrongCredentialWithoutProviderContact(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "inventory.db"))
	defer db.Close()
	installRouteTables(t, db)
	providerCalls := 0
	runtime := activeRouteRuntime(t, func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
		providerCalls++
		return seam.ProviderModelList{}, nil
	})
	defer runtime.Close()
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "another-credential"}
	a := New(db, runtime, nil)
	observed, err := a.RefreshRoute(ctx, 7, route)
	if err == nil || observed.Outcome != Unavailable || observed.CredentialGeneration != 0 || providerCalls != 0 {
		t.Fatalf("wrong credential reached provider: %+v, calls=%d err=%v", observed, providerCalls, err)
	}
	snapshot, err := a.ReadRoute(ctx, 7, route)
	if err != nil || snapshot.Current || !snapshot.Stale || snapshot.LatestAttempt == nil || snapshot.LatestAttempt.Outcome != Unavailable {
		t.Fatalf("unavailable route not retained: %+v, %v", snapshot, err)
	}
}

func TestRouteInventoryPersistsAndReadsBackOptionalModelCapabilities(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "capabilities.db"))
	defer db.Close()
	installRouteTables(t, db)
	supported := true
	models := []seam.ProviderModel{{ID: "future-model", DisplayName: "Future Model", Line: "new-line",
		Lifecycle: "active", Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{
			Levels: map[string]seam.ModelCapabilitySupport{"new-effort": {Supported: &supported}}, Default: "new-effort"}}}}
	runtime := activeRouteRuntime(t, func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
		return seam.ProviderModelList{Models: models, ProviderRequestID: "capability-list"}, nil
	})
	defer runtime.Close()
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "credential"}
	a := New(db, runtime, nil)
	observed, err := a.RefreshRoute(ctx, 7, route)
	if err != nil || observed.Outcome != Success || observed.ModelCount != 1 || observed.Models[0].Capabilities == nil {
		t.Fatalf("capability observation failed: %+v, %v", observed, err)
	}
	// The provider-owned input may be reused or mutated immediately after return.
	// The retained observation and readback must own their own values.
	supported = false
	models[0].Capabilities.Effort.Levels["new-effort"] = seam.ModelCapabilitySupport{}
	snapshot, err := a.ReadRoute(ctx, 7, route)
	if err != nil || snapshot.LastSuccess == nil || len(snapshot.LastSuccess.Models) != 1 {
		t.Fatalf("capability readback missing: %+v, %v", snapshot, err)
	}
	model := snapshot.LastSuccess.Models[0]
	if model.Line != "new-line" || model.Lifecycle != "active" || model.Capabilities == nil || model.Capabilities.Effort == nil ||
		model.Capabilities.Effort.Default != "new-effort" || model.Capabilities.Effort.Levels["new-effort"].Supported == nil ||
		!*model.Capabilities.Effort.Levels["new-effort"].Supported {
		t.Fatalf("retained optional model facts changed or disappeared: %+v", model)
	}
}
