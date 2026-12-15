package providerhost

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/provider/ollama"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type inventoryWitnessCredential struct{}

func (inventoryWitnessCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (inventoryWitnessCredential) Generation() int64                       { return 1 }
func (inventoryWitnessCredential) AuthClass() seam.AuthClass               { return seam.AuthClassLocalPolicy }
func (inventoryWitnessCredential) Apply(*http.Request) error               { return nil }

func TestOllamaRouteInventorySurvivesSlowAndHungTags(t *testing.T) {
	ctx := context.Background()
	var requests, attempts atomic.Int32
	var hang atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			call := requests.Add(1)
			if hang.Load() {
				<-r.Context().Done()
				return
			}
			if call == 1 {
				time.Sleep(5 * time.Second)
			}
			_, _ = io.WriteString(w, `{"models":[{"name":"test:latest","capabilities":["completion"]}]}`)
		case "/api/show":
			_, _ = io.WriteString(w, `{"capabilities":["completion"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })

	runtime := providerruntime.New(providerruntime.Options{Logger: log})
	defer runtime.Close()
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	discovery := modeldiscovery.New(h, runtime, log)
	route := SourceModelsAccountRoute{AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: providerconfig.RouteTypeOllamaLocalProxy, RouteGeneration: 1, ConfigRevision: 1, CredentialReferenceID: "credential"}
	client := *server.Client()
	client.Transport = inventoryWitnessTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/tags" && attempts.Add(1) == 1 {
			return nil, context.DeadlineExceeded
		}
		return server.Client().Transport.RoundTrip(req)
	})
	discoverer, err := ollama.NewRouteDiscoverer(route.RouteTypeID, server.URL, &client)
	if err != nil {
		t.Fatal(err)
	}
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: 1}
	candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{
		Key: key, AccountID: "account", RouteType: seam.OpaqueID(route.RouteTypeID), CredentialReference: "credential",
		CredentialGeneration: 1, Credential: inventoryWitnessCredential{}, DiscoverModels: discoverer.DiscoverModels,
	}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	command := NewSourceModels(nil, nil, log, WithRuntimeAccountModels(runtime), WithRouteModelDiscovery(discovery))
	command.accounts = func(context.Context, string) (SourceModelsAccountRoute, error) { return route, nil }
	command.accountsExact = func(context.Context, string, string) (SourceModelsAccountRoute, error) { return route, nil }
	list := func(ctx context.Context, force bool) seam.SourceModelsReply {
		t.Helper()
		reply, err := command.List(ctx, seam.SourceModelsRequest{CommandID: seam.NewOpaqueID(),
			AccountID: "account", RouteInstanceID: "route", Force: force})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	coordinate := modeldiscovery.RouteCoordinate{AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: seam.OpaqueID(route.RouteTypeID), RouteGeneration: 1, CredentialReference: "credential"}
	checkRetained := func(wantStale bool, observationID seam.OpaqueID) {
		t.Helper()
		snapshot, err := discovery.ReadRoute(ctx, 1, coordinate)
		if err != nil || !snapshot.Current || snapshot.Stale != wantStale || snapshot.LastSuccess == nil ||
			snapshot.LastSuccess.ID != observationID || len(snapshot.LastSuccess.Models) != 1 ||
			snapshot.LastSuccess.Models[0].ID != "test:latest" {
			t.Fatalf("retained inventory (stale=%v): %+v, %v", wantStale, snapshot, err)
		}
	}

	started := time.Now()
	first := list(ctx, true)
	if !first.InventoryObserved || len(first.Models) != 1 || requests.Load() != 1 {
		t.Fatalf("slow listing after retry: %+v, tags requests=%d", first, requests.Load())
	}
	t.Logf("tags returned one model in %s after one transport timeout retry", time.Since(started).Round(time.Millisecond))
	checkRetained(false, first.ObservationID)
	if retained := list(ctx, false); retained.ObservationID != first.ObservationID || requests.Load() != 1 {
		t.Fatalf("ordinary reread contacted Ollama: %+v, tags requests=%d", retained, requests.Load())
	}

	hang.Store(true)
	for range 2 {
		short, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
		failed := list(short, true)
		cancel()
		if failed.InventoryObserved || failed.CauseDetail != "refresh_timeout" {
			t.Fatalf("hung listing: %+v", failed)
		}
		checkRetained(true, first.ObservationID)
	}
	if requests.Load() != 3 {
		t.Fatalf("hung requests did not both reach stub: %d total", requests.Load())
	}
	hang.Store(false)
	recovered := list(ctx, true)
	if !recovered.InventoryObserved || recovered.ObservationID == first.ObservationID {
		t.Fatalf("recovery did not observe a fresh inventory: %+v", recovered)
	}
	checkRetained(false, recovered.ObservationID)
	output := logs.String()
	if strings.Count(output, `"level":"WARN","msg":"route model discovery failed"`) != 1 ||
		strings.Count(output, `"level":"INFO","msg":"route model discovery recovered"`) != 1 ||
		strings.Contains(output, `"level":"ERROR"`) || !strings.Contains(output, `"outcome":"superseded"`) ||
		!strings.Contains(output, `"type":"transport_timeout"`) {
		t.Fatalf("unexpected outage/recovery diagnostics:\n%s", output)
	}
	t.Log("two hung refreshes: retained model stayed current-route and stale, one WARN; recovery: one INFO; zero ERROR")
}

func TestOllamaCredentialDiscoveryProbesVersionWithoutListingTags(t *testing.T) {
	var tags atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = io.WriteString(w, `{"version":"stub"}`)
		case "/api/tags":
			tags.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	discoverer := NewCredentialDiscovery(nil, nil, quietLogger())
	discoverer.client.Transport = inventoryWitnessTransport(func(r *http.Request) (*http.Response, error) {
		req := r.Clone(r.Context())
		req.URL.Host = endpoint.Host
		return server.Client().Transport.RoundTrip(req)
	})
	if row := discoverer.ollamaLocalRow(context.Background(), "probe"); row.State != seam.CredentialSourceFound || tags.Load() != 0 {
		t.Fatalf("daemon probe: %+v, tags requests=%d", row, tags.Load())
	}
}

type inventoryWitnessTransport func(*http.Request) (*http.Response, error)

func (f inventoryWitnessTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
