package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouteModelFactsUseExactLatestRetainedModel(t *testing.T) {
	finished := time.Now().UTC()
	route := modeldiscovery.RouteCoordinate{AccountID: "a", RouteInstanceID: "r", RouteTypeID: "t", RouteGeneration: 3, CredentialReference: "c"}
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "a", RouteInstanceID: "r", RouteTypeID: "t",
		RouteGeneration: 3, CredentialReference: "c", CredentialGeneration: 4, VendorModelID: "future-model", ObservationID: "older"}}
	value := false
	facts := &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{"future": {Supported: &value}}}}
	receipt := &modeldiscovery.RouteObservation{ID: "newest", Route: route, CredentialGeneration: 5, FinishedAt: &finished, Outcome: modeldiscovery.Success,
		Models: []seam.ProviderModel{{ID: "future-model", Capabilities: facts}}}
	attachRouteModelObservation(&choice, modeldiscovery.RouteSnapshot{RequestedRoute: route, LastSuccess: receipt})
	if choice.ObservationID != "newest" || choice.CredentialGeneration != 5 || choice.Capabilities == nil || *choice.Capabilities.Effort.Levels["future"].Supported {
		t.Fatalf("not exact observed facts: %+v", choice)
	}
	value = true
	if *choice.Capabilities.Effort.Levels["future"].Supported {
		t.Fatal("accepted fact aliases inventory")
	}
	missing := choice
	missing.VendorModelID, missing.Capabilities = "typed-future-model", nil
	attachRouteModelObservation(&missing, modeldiscovery.RouteSnapshot{RequestedRoute: route, LastSuccess: receipt})
	if missing.Capabilities != nil {
		t.Fatal("another model lent capabilities to a typed ID")
	}
}

func TestRouteModelEqualitySurvivesOmittedEmptyMaps(t *testing.T) {
	a := &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}}}}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var b seam.RouteModelCoordinate
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	if !seam.EqualRouteModelCoordinates(a, &b) {
		t.Fatal("JSON roundtrip changed value equality")
	}
}
