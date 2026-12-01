package message

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouteAdmissionIgnoresHostCoordinateRevisionCompleteness(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", RouteGeneration: 4,
		CredentialReference: "credential", ConfigurationRevision: 0, BillingLaneID: "payer",
		VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary,
	}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	adapter := &fakeAdapter{}
	candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key,
		AccountID: choice.AccountID, RouteType: choice.RouteTypeID, CredentialReference: choice.CredentialReference,
		CredentialGeneration: 5, Credential: fakeHandle{ref: choice.CredentialReference, gen: 5},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil },
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	a := &Authority{runtime: runtime, store: store, readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return choice, seam.UsageBindingMetadata{BillingLaneID: "payer"}, nil
	}}
	cmd := newTestCommand("conversation", "head", 1)
	cmd.ModelBindingID = ""
	cmd.RouteModel = &choice.RouteModelIntent
	binding, provider, selected, failure := a.selectRouteModelProvider(ctx, seam.ConfigRevisionInt(1), cmd)
	defer provider.release()
	if failure != nil || selected == nil || selected.ConfigurationRevision != 0 || binding.VendorModelID != "model" || provider.adapter != adapter {
		t.Fatalf("host coordinate revision blocked route request: binding=%+v selected=%+v failure=%+v", binding, selected, failure)
	}
	if selected.CredentialGeneration != 5 || selected.ObservationAt.After(time.Now()) {
		t.Fatalf("lease coordinate not frozen: %+v", selected)
	}
}
