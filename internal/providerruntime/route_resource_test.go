package providerruntime

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeTestCredential struct{}

type routeTestAdapter struct{ bindingID seam.OpaqueID }

func (a routeTestAdapter) BindingID() seam.OpaqueID { return a.bindingID }
func (routeTestAdapter) Dispatch(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
	return seam.DispatchOutcome{}, nil
}

func (routeTestCredential) ReferenceID() seam.CredentialReferenceID { return "cred-a" }
func (routeTestCredential) Generation() int64                       { return 5 }
func (routeTestCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

func TestPrepareRoutesOwnsZeroModelRoute(t *testing.T) {
	registry := New(Options{})
	defer registry.Close()
	key := ResourceKey{RouteInstanceID: "route-empty", Generation: 1}
	candidate, err := registry.PrepareRoutes(1, nil,
		[]RouteResource{{Key: key, AccountID: "account", RouteType: "RT-GEMINI-API-GENERATE-CONTENT"}},
		[]ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}},
	)
	if err != nil {
		t.Fatalf("zero-model route preparation failed: %v", err)
	}
	if len(candidate.Snapshot().Bindings) != 0 {
		t.Fatalf("zero-model route acquired bindings: %d", len(candidate.Snapshot().Bindings))
	}
	if got := registry.Diagnostics().ResourceCount; got != 1 {
		t.Fatalf("route owner count = %d, want 1", got)
	}
	if state, err := registry.Activate(context.Background(), 0, candidate, func(context.Context, ActivationProposal) (CommitState, error) { return Committed, nil }); err != nil || state != Committed {
		t.Fatalf("activate zero-model route candidate: state=%s err=%v", state, err)
	}
	if got := registry.Diagnostics().ActiveRevision; got != 1 {
		t.Fatalf("active revision = %d, want 1", got)
	}
	next, err := registry.PrepareRevision(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("prepare settings revision with route-only resource: %v", err)
	}
	if state, err := registry.Activate(context.Background(), 1, next, func(context.Context, ActivationProposal) (CommitState, error) { return Committed, nil }); err != nil || state != Committed {
		t.Fatalf("activate carried route-only resource: state=%s err=%v", state, err)
	}
	if got := registry.Diagnostics(); got.ActiveRevision != 2 || got.ResourceCount != 1 || got.Resources[0].RouteInstanceID != "route-empty" || !got.Resources[0].Active {
		t.Fatalf("route-only resource was not retained across revision: %+v", got)
	}
}

func TestZeroBindingRouteDiscoveryIsExactAndSurvivesRevision(t *testing.T) {
	ctx := context.Background()
	r := New(Options{})
	defer r.Close()
	key := ResourceKey{RouteInstanceID: "route-a", Generation: 4}
	called := 0
	resource := RouteResource{Key: key, AccountID: "account-a", RouteType: "RT-OPENAI-API-HTTP",
		CredentialReference: "cred-a", CredentialGeneration: 5, Credential: routeTestCredential{},
		AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
			if coordinate.VendorModelID != "model-a" {
				t.Fatal("wrong model reached route adapter factory")
			}
			return routeTestAdapter{bindingID: coordinate.ModelBindingID}, nil
		},
		DiscoverModels: func(_ context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
			if credential.ReferenceID() != "cred-a" || credential.Generation() != 5 {
				t.Fatal("wrong credential generation")
			}
			called++
			return seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "model-a"}}}, nil
		}}
	candidate, err := r.PrepareRoutes(1, nil, []RouteResource{resource}, []ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Activate(ctx, 0, candidate, func(context.Context, ActivationProposal) (CommitState, error) { return Committed, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = r.AcquireRoute(ctx, key, "other-account", resource.RouteType, "cred-a"); err == nil {
		t.Fatal("another account leased route")
	}
	if _, err = r.AcquireRoute(ctx, key, resource.AccountID, resource.RouteType, "other-credential"); err == nil {
		t.Fatal("another credential leased route")
	}
	lease, err := r.AcquireRoute(ctx, key, resource.AccountID, resource.RouteType, "cred-a")
	if err != nil {
		t.Fatal(err)
	}
	listing, err := lease.DiscoverModels(ctx)
	if err != nil || len(listing.Models) != 1 || called != 1 {
		t.Fatalf("route discovery: %+v, %v", listing, err)
	}
	choice := seam.BindingCoordinate{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: resource.RouteType,
		RouteGeneration: 4, VendorModelID: "model-a", ExecutionMode: seam.ExecutionModeOrdinary}
	if adapter, err := lease.AdapterForModel(choice); err != nil || adapter == nil || adapter.BindingID() != "" {
		t.Fatalf("route model adapter unavailable: %v", err)
	}
	boundChoice := choice
	boundChoice.ModelBindingID = "binding-new"
	if adapter, err := lease.AdapterForModel(boundChoice); err != nil || adapter == nil || adapter.BindingID() != boundChoice.ModelBindingID {
		t.Fatalf("route binding adapter unavailable: %v", err)
	}
	activeLease, err := r.AcquireActiveRoute(ctx, 1, key, resource.AccountID, resource.RouteType, "cred-a")
	if err != nil {
		t.Fatalf("active route reuse lease unavailable: %v", err)
	}
	_ = activeLease.Release(ctx)
	wrong := choice
	wrong.AccountID = "other-account"
	if _, err := lease.AdapterForModel(wrong); err == nil {
		t.Fatal("cross-account model adapter accepted")
	}
	_ = lease.Release(ctx)
	next, err := r.PrepareRevision(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Activate(ctx, 1, next, func(context.Context, ActivationProposal) (CommitState, error) { return Committed, nil }); err != nil {
		t.Fatal(err)
	}
	// An older observed revision is recorded, not refused: the carried route is
	// the active one and its identity and credential checks pass.
	carried, err := r.AcquireActiveRoute(ctx, 1, key, resource.AccountID, resource.RouteType, "cred-a")
	if err != nil {
		t.Fatalf("carried route refused for an older observed revision: %v", err)
	}
	_ = carried.Release(ctx)
	lease, err = r.AcquireRoute(ctx, key, resource.AccountID, resource.RouteType, "cred-a")
	if err != nil {
		t.Fatal(err)
	}
	_, err = lease.DiscoverModels(ctx)
	_ = lease.Release(ctx)
	if err != nil || called != 2 {
		t.Fatalf("revision carry lost route discovery: calls=%d err=%v", called, err)
	}
}
