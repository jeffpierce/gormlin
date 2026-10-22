//go:build windows

package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A synthetic key exercises the real protected source, activation, and runtime
// readback without making a provider request or depending on a live account.
func TestFreshOpenAIKeyRouteConnectsWithoutModel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := freshStartupLedger(t, root)
	authority := freshStartupConfig(t, db, root, true)
	log := slog.New(slog.DiscardHandler)
	resources, options, err := openHostProviderResources(ctx, authority, db, cliFlags{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resources.Close(ctx)
	if _, err := providerhost.Bootstrap(ctx, resources, authority, options); err != nil {
		t.Fatal(err)
	}
	const sourceID, accountID, routeID, referenceID, laneID = "source-demo", "account-demo", "route-demo", "reference-demo", "payer-demo"
	revision := authority.Current().Revision
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint-demo", PrincipalID: "principal-demo", HostID: "host-demo", Generation: 1}
	request := seam.APIKeyConnectRequest{Action: "connect", CommandID: "connect-demo", Provider: seam.APIKeyProviderOpenAI, AccountID: accountID, AccountLabel: "OpenAI", AccountPurpose: "API", BillingLaneID: laneID, BillingLaneLabel: "OpenAI", RouteInstanceID: routeID, RouteLabel: "OpenAI", CredentialSourceID: sourceID, CredentialReferenceID: referenceID}
	reply, err := providerhost.NewAPIKeyConnector(db, authority, resources, endpoint, log).Connect(ctx, request, []byte("synthetic-test-key"), func(context.Context) (seam.APIKeyInventory, error) {
		return seam.APIKeyInventory{Observed: true, Models: []seam.ProviderModel{}}, nil
	})
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			t.Fatalf("route activation: code=%s cause=%s message=%s", typed.Code, typed.UnderlyingCause.Type, typed.Message)
		}
		t.Fatal(err)
	}
	if reply.Status != "connected" || reply.ResultingRevision != revision+1 {
		t.Fatalf("route activation did not publish: status=%s revision=%d", reply.Status, reply.ResultingRevision)
	}
	topology, err := providerhost.NewAdminReader(authority, resources).ReadProviderTopology(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if topology.RuntimeState != seam.TopologyStateActive || topology.RuntimeRevision != reply.ResultingRevision ||
		len(topology.Routes) != 1 || len(topology.Resources) != 1 || !topology.Resources[0].Active || len(topology.Bindings) != 0 {
		t.Fatalf("model-free OpenAI route not active in readback: state=%s routes=%d resources=%d bindings=%d",
			topology.RuntimeState, len(topology.Routes), len(topology.Resources), len(topology.Bindings))
	}
	if err := resources.Close(ctx); err != nil {
		t.Fatal(err)
	}
	authority.Close()
	reopenedAuthority := freshStartupConfig(t, db, root, true)
	reopened, reopenOptions, err := openHostProviderResources(ctx, reopenedAuthority, db, cliFlags{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(ctx)
	if _, err := providerhost.Bootstrap(ctx, reopened, reopenedAuthority, reopenOptions); err != nil {
		t.Fatalf("model-free OpenAI route failed to restart: %v", err)
	}
	restarted, err := providerhost.NewAdminReader(reopenedAuthority, reopened).ReadProviderTopology(ctx)
	if err != nil || restarted.RuntimeState != seam.TopologyStateActive || len(restarted.Resources) != 1 || !restarted.Resources[0].Active {
		t.Fatalf("model-free OpenAI route lost after restart: state=%s resources=%d err=%v", restarted.RuntimeState, len(restarted.Resources), err)
	}
}
