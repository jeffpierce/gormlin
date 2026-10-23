package modeldiscovery

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeEvidenceCredential struct{ generation int64 }

func (c routeEvidenceCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (c routeEvidenceCredential) Generation() int64                       { return c.generation }
func (routeEvidenceCredential) AuthClass() seam.AuthClass                 { return seam.AuthClassAPIKey }

func routeEvidenceRuntime(t *testing.T, revision uint64, routeGeneration int, credentialGeneration int64,
	discover func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)) *providerruntime.Registry {
	t.Helper()
	ctx := context.Background()
	runtime := providerruntime.New(providerruntime.Options{})
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: routeGeneration}
	candidate, err := runtime.PrepareRoutes(revision, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: "account", RouteType: "route-type", CredentialReference: "credential",
		CredentialGeneration: credentialGeneration, Credential: routeEvidenceCredential{credentialGeneration}, DiscoverModels: discover,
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

func TestLatestRouteEvidenceCarriesOnlyWithinCredentialGeneration(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "route-evidence.db"))
	defer db.Close()
	installRouteTables(t, db)
	goodListing := func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
		return seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "model-a"}}}, nil
	}
	firstRuntime := routeEvidenceRuntime(t, 10, 3, 5, goodListing)
	firstRoute := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "credential"}
	if observation, err := New(db, firstRuntime, nil).RefreshRoute(ctx, 10, firstRoute); err != nil || observation.Outcome != Success {
		t.Fatalf("initial listing: observation=%+v err=%v", observation, err)
	}
	firstRuntime.Close()
	failedRuntime := routeEvidenceRuntime(t, 11, 4, 5, func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
		return seam.ProviderModelList{}, errors.New("provider unavailable")
	})
	failedRoute := firstRoute
	failedRoute.RouteGeneration = 4
	if observation, err := New(db, failedRuntime, nil).RefreshRoute(ctx, 11, failedRoute); err == nil || observation.Outcome != Failed {
		t.Fatalf("newer failure: observation=%+v err=%v", observation, err)
	}
	failedRuntime.Close()

	currentRuntime := routeEvidenceRuntime(t, 12, 8, 5, goodListing)
	defer currentRuntime.Close()
	currentRoute := firstRoute
	currentRoute.RouteGeneration = 8
	authority := New(db, currentRuntime, nil)
	evidence, err := authority.ReadLatestRouteEvidence(ctx, 12, currentRoute, 5)
	if err != nil || !evidence.Current || evidence.LatestAttempt == nil || evidence.LastSuccess == nil ||
		evidence.LatestAttempt.Outcome != Failed || evidence.LatestAttempt.Route.RouteGeneration != 4 ||
		evidence.LastSuccess.Route.RouteGeneration != 3 || evidence.LastSuccess.Models[0].ID != "model-a" {
		t.Fatalf("same credential generation did not carry evidence: evidence=%+v err=%v", evidence, err)
	}
	wrongGeneration, err := authority.ReadLatestRouteEvidence(ctx, 12, currentRoute, 6)
	if err != nil || wrongGeneration.Current || wrongGeneration.LatestAttempt != nil || wrongGeneration.LastSuccess != nil {
		t.Fatalf("different credential generation reused evidence: evidence=%+v err=%v", wrongGeneration, err)
	}
}
