package modeldiscovery

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFinishRouteMergesAvailabilityRecordedDuringListing(t *testing.T) {
	a := &Authority{log: slog.Default()}
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
		RouteGeneration: 2, CredentialReference: "credential"}
	started := time.Now().UTC()
	listing := RouteObservation{ID: "listing", StartedAt: started, ConfigurationRevision: 4,
		Route: route, CredentialGeneration: 3, Outcome: Success, ProviderRequestID: "request"}
	sequence, err := a.startRoute(context.Background(), listing)
	if err != nil {
		t.Fatal(err)
	}
	mark := RouteObservation{ID: "availability", StartedAt: started, ConfigurationRevision: 4,
		Route: route, CredentialGeneration: 3, Outcome: Unavailable,
		ModelAvailability: &ModelAvailabilityObservation{OperationID: "operation", ModelID: "model-a",
			State: "unavailable", HTTPStatus: 404, Cause: "model_retired"}}
	if _, err := a.persistModelAvailability(context.Background(), &mark, false); err != nil {
		t.Fatal(err)
	}
	inventory, err := validateModels(seam.ProviderModelList{Models: []seam.ProviderModel{{ID: "model-a", DisplayName: "Model A"}}})
	if err != nil {
		t.Fatal(err)
	}
	finished := time.Now().UTC()
	listing.FinishedAt, listing.Cause = &finished, "inventory_observed"
	if err := a.finishRoute(context.Background(), sequence, &listing, inventory); err != nil {
		t.Fatal(err)
	}
	if len(listing.Models) != 1 || listing.Models[0].UnavailableReason != seam.ProviderModelUnavailableGeminiRetired {
		t.Fatalf("returned inventory omitted concurrent mark: %+v", listing.Models)
	}
	a.mem.mu.Lock()
	sc := a.mem.routeScopes()[routeScopeKey(route, 4)]
	defer a.mem.mu.Unlock()
	if sc.success == nil || sc.success.Models[0].UnavailableReason != seam.ProviderModelUnavailableGeminiRetired {
		t.Fatalf("published inventory omitted concurrent mark: %+v", sc.success)
	}
	if sc.latest == nil || sc.latest.ID != mark.ID {
		t.Fatalf("latest event was overwritten by listing completion: %+v", sc.latest)
	}
}

func TestFinishRouteReportsSupersededListing(t *testing.T) {
	a := &Authority{log: slog.Default()}
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
		RouteGeneration: 2, CredentialReference: "credential"}
	first := RouteObservation{ID: "first", ConfigurationRevision: 4, Route: route}
	firstSequence, err := a.startRoute(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	newer := RouteObservation{ID: "newer", ConfigurationRevision: 4, Route: route}
	if _, err := a.startRoute(context.Background(), newer); err != nil {
		t.Fatal(err)
	}
	first.Outcome, first.Cause = Success, "inventory_observed"
	err = a.finishRoute(context.Background(), firstSequence, &first, []byte(`[]`))
	var discoveryErr *Error
	if !errors.As(err, &discoveryErr) || discoveryErr.Cause != "listing_superseded" {
		t.Fatalf("got %v, want listing_superseded", err)
	}
	a.mem.mu.Lock()
	defer a.mem.mu.Unlock()
	sc := a.mem.routeScopes()[routeScopeKey(route, 4)]
	if sc.success != nil || sc.latest == nil || sc.latest.ID != newer.ID {
		t.Fatalf("superseded listing changed retained state: %+v", sc)
	}
}
