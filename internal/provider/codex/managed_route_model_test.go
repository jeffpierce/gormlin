package codex

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestManagedRecoverySelectionDistinguishesUnboundRouteModel(t *testing.T) {
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: managedRouteTypeID,
		RouteGeneration: 2, CredentialReference: "credential", CredentialGeneration: 3,
		ConfigurationRevision: 4, BillingLaneID: "payer", VendorModelID: "gpt-6-sol",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "observation",
	}, ObservationAt: time.Now().UTC()}
	authority := &seam.AttemptAuthority{Binding: choice.BindingProjection(), RouteModel: choice,
		CredentialReferenceID: "credential", CredentialGeneration: 3}
	if !managedAttemptSelectionValid(authority) {
		t.Fatal("qualified route-model authority refused")
	}
	changed := *authority
	changed.RouteModel = nil
	if managedAttemptSelectionValid(&changed) {
		t.Fatal("blank binding accepted without route-model provenance")
	}
	changed = *authority
	changed.CredentialGeneration++
	if managedAttemptSelectionValid(&changed) {
		t.Fatal("stale credential generation accepted")
	}
	changed = *authority
	changed.Binding.VendorModelID = "other-model"
	if managedAttemptSelectionValid(&changed) {
		t.Fatal("changed model accepted")
	}
}
