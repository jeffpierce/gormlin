package providerhost

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type compatRestartCodec struct{}

func (compatRestartCodec) EncodeBody(seam.DispatchRequest) ([]byte, error) { return []byte("{}"), nil }

// The 2026-11-03 witness end to end: a compat account connected through the
// real connector publishes in its session, and after a restart on the same
// data root it publishes again instead of looping on route recovery.
func TestCompatAccountPublishesAfterRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	listing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"test/model-a","object":"model"}]}`)
	}))
	defer listing.Close()
	launch := func() (*Resources, *config.Authority, *homes.Homes) {
		log := quietLogger()
		h, err := homes.Open(root, log)
		if err != nil {
			t.Fatal(err)
		}
		authority, err := config.OpenAuthorityWithOptions(ctx, h, config.Defaults(), config.InitialSeedOptions{}, log)
		if err != nil {
			t.Fatal(err)
		}
		resources, err := Open(ctx, Options{Homes: h, Config: authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
			RequestCodec: compatRestartCodec{}, StreamCodec: anthropic.NewSSECodec(log), Usage: usage.NewStore(h, log), Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Bootstrap(ctx, resources, authority, BootstrapOptions{}); err != nil {
			t.Fatalf("bootstrap: %v", err)
		}
		return resources, authority, h
	}
	route := string(seam.NewOpaqueID())

	first, authority, h := launch()
	connector := NewAPIKeyConnector(h, authority, first, seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}, quietLogger())
	request := seam.APIKeyConnectRequest{Action: "connect", CommandID: seam.NewOpaqueID(), Provider: seam.APIKeyProviderOpenAICompat,
		AccountID: string(seam.NewOpaqueID()), AccountLabel: "Test host", AccountPurpose: "api", BillingLaneID: string(seam.NewOpaqueID()),
		BillingLaneLabel: "Test host", RouteInstanceID: route, RouteLabel: "Test host", CredentialSourceID: string(seam.NewOpaqueID()),
		CredentialReferenceID: string(seam.NewOpaqueID()),
		Compat:                &seam.CompatConnect{BaseURL: listing.URL + "/v1", HostKind: compatdialect.KindCustom, DisplayName: "Test host", PriceSource: compatdialect.PriceUnpriced}}
	operation, finish := connector.Track(request.CommandID)
	reply, err := connector.Connect(operation, request, []byte("placeholder-key"), nil)
	finish()
	if err != nil || reply.Status != "connected" {
		t.Fatalf("connect: status=%q cause=%q err=%v", reply.Status, reply.Cause, err)
	}
	if cause, ok := routePublished(first.Runtime.Diagnostics(), route); !ok {
		t.Fatalf("connect session did not publish the route: %s", cause)
	}
	connector.Close()
	if err := first.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}

	second, _, _ := launch()
	defer func() { _ = second.Close(ctx) }()
	// Startup recovery is asynchronous; give it the window the witness looped in.
	deadline := time.Now().Add(3 * time.Second)
	cause, ok := routePublished(second.Runtime.Diagnostics(), route)
	for !ok && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		cause, ok = routePublished(second.Runtime.Diagnostics(), route)
	}
	if !ok {
		t.Fatalf("after restart the route did not publish: %s", cause)
	}
}

func routePublished(d providerruntime.Diagnostics, route string) (string, bool) {
	for _, row := range d.Unavailable {
		if string(row.RouteInstanceID) == route {
			return "unavailable stage=" + row.Stage + " cause=" + row.Cause, false
		}
	}
	for _, resource := range d.Resources {
		if resource.RouteInstanceID == route && resource.Active {
			return "", true
		}
	}
	return "no active resource", false
}
