package config

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAcceptedRouteModelCoordinateAllowsObservationRefreshButPinsTarget(t *testing.T) {
	supported := true
	accepted := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "native",
		RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 8,
		ConfigurationRevision: 12, BillingLaneID: "payer", VendorModelID: "future-model",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "observation",
	}, Capabilities: &seam.ModelCapabilities{
		Effort: &seam.ModelEffortCapability{Supported: &supported, Default: "medium"},
	}, ObservationAt: time.Date(2026, 10, 14, 1, 2, 3, 0, time.UTC),
		ObservationProvenance: seam.RouteModelObservationRetained}

	decoded := accepted
	decoded.Capabilities = seam.CloneModelCapabilities(accepted.Capabilities)
	decoded.ObservationID = "new-observation"
	decoded.ObservationAt = decoded.ObservationAt.Add(time.Minute)
	decoded.Capabilities.Effort.Default = "high"
	if !sameAcceptedRouteModelCoordinate(&decoded, accepted) {
		t.Fatal("same accepted route target was rejected after observation refresh")
	}
	decoded.CredentialGeneration++
	if sameAcceptedRouteModelCoordinate(&decoded, accepted) {
		t.Fatal("changed credential generation was treated as the same accepted target")
	}
}
