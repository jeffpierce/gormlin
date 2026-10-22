package main

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouteModelObservationIsEvidenceNotEligibility(t *testing.T) {
	finished := time.Now().UTC()
	intent := seam.RouteModelIntent{VendorModelID: "model-a", ObservationID: "obs-a", CredentialGeneration: 5}
	success := &modeldiscovery.RouteObservation{ID: "obs-a", CredentialGeneration: 5,
		Outcome: modeldiscovery.Success, FinishedAt: &finished, Models: []seam.ProviderModel{{ID: "model-a"}}}
	snapshot := modeldiscovery.RouteSnapshot{Current: true, LatestAttempt: success, LastSuccess: success}
	if got, found := routeModelObservationTime(intent, snapshot); !found || !got.Equal(finished) {
		t.Fatalf("saved observation time missing: %s found=%t", got, found)
	}
	success.Models[0].UnavailableReason = "chat_capability_unproven"
	if got, found := routeModelObservationTime(intent, snapshot); !found || !got.Equal(finished) {
		t.Fatal("capability note changed observation provenance")
	}
	snapshot.Stale = true
	if _, found := routeModelObservationTime(intent, snapshot); !found {
		t.Fatal("historical receipt disappeared when inventory became stale")
	}
	missing := intent
	missing.VendorModelID = "model-b"
	if _, found := routeModelObservationTime(missing, snapshot); !found {
		t.Fatal("model ID incorrectly used as an inventory eligibility gate")
	}
	failed := *success
	failed.Outcome = modeldiscovery.Failed
	failed.Models = nil
	snapshot.LatestAttempt, snapshot.LastSuccess = &failed, nil
	if got, found := routeModelObservationTime(intent, snapshot); !found || !got.Equal(finished) {
		t.Fatal("failed listing receipt provenance was lost")
	}
	stale := intent
	stale.ObservationID = "older-observation"
	if got, found := routeModelObservationTime(stale, snapshot); found || !got.IsZero() {
		t.Fatal("missing receipt was fabricated")
	}
}
