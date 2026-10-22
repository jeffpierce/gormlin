package continuationpolicy

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeSelectionKeepsRouteModelSeparateFromLegacyBinding(t *testing.T) {
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "native",
		RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 3, BillingLaneID: "payer", VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "observed",
	}, ObservationAt: time.Now().UTC()}
	if sameRouteModelSelection(nil, choice) {
		t.Fatal("legacy binding and unbound route-model selection merged")
	}
	newObservation := *choice
	newObservation.ObservationID = "new-observation"
	newObservation.RouteGeneration = 2
	if !sameRouteModelSelection(choice, &newObservation) {
		t.Fatal("same native model changed only by observation should retain selection")
	}
	newObservation.VendorModelID = "other-model"
	if sameRouteModelSelection(choice, &newObservation) {
		t.Fatal("different native model retained a provider session")
	}
}

func TestNativeCatalogRouteAllowsObservationRefreshAndPinsTheTarget(t *testing.T) {
	original := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "native",
		RouteGeneration: 5, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 3, BillingLaneID: "payer", VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "observation-a",
	}, ObservationAt: time.Now().UTC(), ObservationProvenance: seam.RouteModelObservationRetained,
		Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Default: "medium"}}}
	refreshed := original
	refreshed.ObservationID = "observation-b"
	refreshed.ObservationAt = original.ObservationAt.Add(time.Minute)
	refreshed.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Default: "high"}}
	if !exactCatalogRouteModel(original, &refreshed) {
		t.Fatal("same route target was rejected after a model inventory refresh")
	}

	changes := map[string]func(*seam.RouteModelCoordinate){
		"route_generation":       func(c *seam.RouteModelCoordinate) { c.RouteGeneration++ },
		"credential_generation":  func(c *seam.RouteModelCoordinate) { c.CredentialGeneration++ },
		"credential_reference":   func(c *seam.RouteModelCoordinate) { c.CredentialReference = "other-credential" },
		"configuration_revision": func(c *seam.RouteModelCoordinate) { c.ConfigurationRevision++ },
		"account":                func(c *seam.RouteModelCoordinate) { c.AccountID = "other-account" },
		"route":                  func(c *seam.RouteModelCoordinate) { c.RouteInstanceID = "other-route" },
		"route_type":             func(c *seam.RouteModelCoordinate) { c.RouteTypeID = "other-type" },
		"model":                  func(c *seam.RouteModelCoordinate) { c.VendorModelID = "other-model" },
		"payer":                  func(c *seam.RouteModelCoordinate) { c.BillingLaneID = "other-payer" },
		"mode":                   func(c *seam.RouteModelCoordinate) { c.ExecutionMode = seam.ExecutionModeOrdinary },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			changed := refreshed
			change(&changed)
			if exactCatalogRouteModel(original, &changed) {
				t.Fatal("changed native target retained catalog continuation")
			}
		})
	}
}
