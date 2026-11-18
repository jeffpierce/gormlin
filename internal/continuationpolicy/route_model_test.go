package continuationpolicy

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Codex thread belongs to the account and route; the model is chosen per
// turn, so a model change keeps the thread and another account does not.
func TestNativeThreadOwnerIgnoresModelAndKeepsAccount(t *testing.T) {
	first := seam.BindingCoordinate{ModelBindingID: "binding-a", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "native", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeNativeAgent}
	other := first
	other.ModelBindingID, other.VendorModelID, other.RouteGeneration = "binding-b", "other-model", 2
	if !seam.SameNativeThreadOwner(first, other) {
		t.Fatal("a model change on the same account and route left the thread")
	}
	other.AccountID = "other-account"
	if seam.SameNativeThreadOwner(first, other) {
		t.Fatal("another account kept the thread")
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
