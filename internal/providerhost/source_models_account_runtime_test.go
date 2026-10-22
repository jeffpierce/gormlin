package providerhost

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type accountRuntimeCredential struct {
	ref        seam.CredentialReferenceID
	generation int64
}

func (c accountRuntimeCredential) ReferenceID() seam.CredentialReferenceID { return c.ref }
func (c accountRuntimeCredential) Generation() int64                       { return c.generation }
func (accountRuntimeCredential) AuthClass() seam.AuthClass                 { return seam.AuthClassAPIKey }

type accountRuntimeAdapter struct {
	binding seam.OpaqueID
	want    accountRuntimeCredential
	seen    bool
}

func (a *accountRuntimeAdapter) BindingID() seam.OpaqueID { return a.binding }
func (a *accountRuntimeAdapter) Dispatch(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
	return seam.DispatchOutcome{}, nil
}
func (a *accountRuntimeAdapter) DiscoverModels(_ context.Context, handle seam.CredentialHandle) (seam.ProviderModelList, error) {
	got, ok := handle.(accountRuntimeCredential)
	if !ok || got != a.want {
		return seam.ProviderModelList{}, context.Canceled
	}
	a.seen = true
	return seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "account-scoped-model"}}}, nil
}

func TestAccountListingUsesExactActiveRuntimeCredential(t *testing.T) {
	ctx := context.Background()
	credential := accountRuntimeCredential{ref: "credential-a", generation: 9}
	adapter := &accountRuntimeAdapter{binding: "binding-a", want: credential}
	registry := providerruntime.New(providerruntime.Options{})
	defer registry.Close()
	key := providerruntime.ResourceKey{RouteInstanceID: "route-a", Generation: 4}
	candidate, err := registry.PrepareRoutes(7, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: "account-a", RouteType: "RT-OPENAI-API-HTTP",
		CredentialReference: credential.ref, CredentialGeneration: credential.generation,
		Credential: credential, DiscoverModels: adapter.DiscoverModels,
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	command := NewSourceModels("p1", nil, nil, quietLogger(), WithRuntimeAccountModels(registry))
	command.accounts = func(context.Context, string) (SourceModelsAccountRoute, error) {
		return SourceModelsAccountRoute{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "RT-OPENAI-API-HTTP",
			RouteGeneration: 4, ConfigRevision: 7,
			CredentialReferenceID: string(credential.ref)}, nil
	}
	reply, err := command.List(ctx, seam.SourceModelsRequest{PrincipalID: "p1", CommandID: "c1", AccountID: "account-a"})
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.seen || !reply.InventoryObserved || reply.CredentialGeneration != 9 || len(reply.Models) != 1 || reply.Models[0].ID != "account-scoped-model" {
		t.Fatalf("account listing did not use its active lease: adapter=%t reply=%+v", adapter.seen, reply)
	}
}
