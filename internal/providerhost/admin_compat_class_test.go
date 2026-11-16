package providerhost

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// An OpenAI-compatible account connected at a localhost address through the
// real connector: while its listing states no price, Admin shows its lane as
// local and a request to it carries class local; once the same port lists
// prices both are metered again. The saved lane stays metered throughout.
func TestLocalCompatAccountLaneFollowsItsListing(t *testing.T) {
	ctx := context.Background()
	var priced atomic.Bool
	listing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		price := ""
		if priced.Load() {
			price = `,"pricing":{"prompt":"0.000001","completion":"0.000002"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qwen3-8b","object":"model"`+price+`}]}`)
	}))
	defer listing.Close()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, config.Defaults(), config.InitialSeedOptions{}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	resources, err := Open(ctx, Options{Homes: h, Config: authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
		RequestCodec: compatRestartCodec{}, StreamCodec: anthropic.NewSSECodec(quietLogger()), Usage: usage.NewStore(h, quietLogger()), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resources.Close(ctx) }()
	if _, err := Bootstrap(ctx, resources, authority, BootstrapOptions{}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	route, lane := string(seam.NewOpaqueID()), string(seam.NewOpaqueID())
	connector := NewAPIKeyConnector(h, authority, resources, seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}, quietLogger())
	defer connector.Close()
	request := seam.APIKeyConnectRequest{Action: "connect", CommandID: seam.NewOpaqueID(), Provider: seam.APIKeyProviderOpenAICompat,
		AccountID: string(seam.NewOpaqueID()), AccountLabel: "Local proxy", AccountPurpose: "api", BillingLaneID: lane,
		BillingLaneLabel: "Local proxy", RouteInstanceID: route, RouteLabel: "Local proxy", CredentialSourceID: string(seam.NewOpaqueID()),
		CredentialReferenceID: string(seam.NewOpaqueID()),
		Compat:                &seam.CompatConnect{BaseURL: listing.URL + "/v1", HostKind: compatdialect.KindOpenRouter, DisplayName: "Local proxy", PriceSource: compatdialect.PriceListing}}
	operation, finish := connector.Track(request.CommandID)
	reply, err := connector.Connect(operation, request, []byte("placeholder-key"), nil)
	finish()
	if err != nil || reply.Status != "connected" {
		t.Fatalf("connect: status=%q cause=%q err=%v", reply.Status, reply.Cause, err)
	}
	reader := NewAdminReader(authority, resources, log)
	// observe lists the models now served, then reads what Admin and a request see.
	observe := func() (shown, sent, saved string) {
		snapshot, err := authority.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		intent := seam.RouteModelIntent{AccountID: seam.OpaqueID(request.AccountID), RouteInstanceID: seam.OpaqueID(route),
			RouteTypeID: providerconfig.RouteTypeOpenAICompatHTTP, RouteGeneration: snapshot.Config.Providers.RouteGenerations[route],
			CredentialReference: seam.CredentialReferenceID(request.CredentialReferenceID), CredentialGeneration: 1,
			ConfigurationRevision: snapshot.Revision, BillingLaneID: seam.OpaqueID(lane), VendorModelID: "qwen3-8b", ExecutionMode: seam.ExecutionModeOrdinary}
		coordinate := modeldiscovery.RouteCoordinate{AccountID: intent.AccountID, RouteInstanceID: intent.RouteInstanceID,
			RouteTypeID: intent.RouteTypeID, RouteGeneration: intent.RouteGeneration, CredentialReference: intent.CredentialReference}
		if _, err := resources.ModelDiscovery.RefreshRoute(ctx, snapshot.Revision, coordinate); err != nil {
			t.Fatalf("list models: %v", err)
		}
		topology, err := reader.ReadProviderTopology(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range topology.BillingLanes {
			if item.ID == lane {
				shown = item.IntendedClass
			}
		}
		observed, err := resources.ModelDiscovery.ReadRoute(ctx, snapshot.Revision, coordinate)
		if err != nil || observed.LastSuccess == nil {
			t.Fatalf("listing not retained: %v", err)
		}
		metadata, _, err := config.RouteModelRequestMetadata(snapshot.Config, intent, observed.LastSuccess.Models, true)
		if err != nil {
			t.Fatalf("request metadata: %v", err)
		}
		for _, item := range snapshot.Config.Providers.Desired.BillingLanes {
			if item.ID == lane {
				saved = item.IntendedClass
			}
		}
		return shown, metadata.IntendedClass, saved
	}
	if shown, sent, saved := observe(); shown != seam.BillingClassLocal || sent != seam.BillingClassLocal || saved != seam.BillingClassMeteredAPI {
		t.Fatalf("a localhost host that states no price: Admin %q, request %q, saved lane %q", shown, sent, saved)
	}
	priced.Store(true)
	if shown, sent, saved := observe(); shown != seam.BillingClassMeteredAPI || sent != seam.BillingClassMeteredAPI || saved != seam.BillingClassMeteredAPI {
		t.Fatalf("the same port listing prices: Admin %q, request %q, saved lane %q", shown, sent, saved)
	}
	var lines []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "request class") || strings.Contains(line, "lane request class") {
			lines = append(lines, line)
		}
	}
	t.Log(strings.Join(lines, "\n"))
	if strings.Contains(strings.Join(lines, "\n"), strings.TrimPrefix(listing.URL, "http://")) {
		t.Fatal("a class line carries the base URL's host")
	}
}
