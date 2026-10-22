package message

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLeasedCredentialRefreshesObservationWithoutChangingSelectedRoute(t *testing.T) {
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "native",
		RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 2,
		ConfigurationRevision: 9, BillingLaneID: "payer", VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "old-inventory",
	}, ObservationAt: time.Now().UTC(), ObservationProvenance: seam.RouteModelObservationRetained,
		Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Default: "medium"}}}

	updated := routeModelWithLeasedCredential(choice, 7)
	if updated.CredentialGeneration != 7 || updated.ObservationID != "" || !updated.ObservationAt.IsZero() ||
		updated.ObservationProvenance != seam.RouteModelObservationUnavailable || updated.Capabilities != nil {
		t.Fatalf("old credential inventory remained attached to current lease: %+v", updated)
	}
	if updated.AccountID != choice.AccountID || updated.RouteInstanceID != choice.RouteInstanceID ||
		updated.RouteTypeID != choice.RouteTypeID || updated.CredentialReference != choice.CredentialReference ||
		updated.BillingLaneID != choice.BillingLaneID || updated.VendorModelID != choice.VendorModelID ||
		updated.ExecutionMode != choice.ExecutionMode || updated.RouteGeneration != choice.RouteGeneration {
		t.Fatalf("credential refresh changed selected route identity: %+v", updated)
	}
	if choice.CredentialGeneration != 2 || choice.ObservationID != "old-inventory" || choice.Capabilities == nil {
		t.Fatalf("helper mutated the source coordinate: %+v", choice)
	}
}
