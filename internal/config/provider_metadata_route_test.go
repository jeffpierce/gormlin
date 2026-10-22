package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouteModelMetadataQualifiesExactUnboundRoute(t *testing.T) {
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	if !ok {
		t.Fatal("Anthropic API route descriptor missing")
	}
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: seam.OpaqueID(descriptor.ID), RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 7,
		ConfigurationRevision: 9, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "observation"}
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "account", VendorID: descriptor.VendorID, Label: "Personal", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: descriptor.IntendedBillingClass}},
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}}}}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: descriptor.ID,
			CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}
	c := Config{Providers: &ProviderState{Desired: desired, RouteGenerations: map[string]int{"route": 4}}}
	metadata, err := RouteModelMetadata(c, choice)
	if err != nil || metadata.BillingLaneID != "payer" || metadata.VendorID != descriptor.VendorID {
		t.Fatalf("qualified route was refused: metadata=%+v err=%v", metadata, err)
	}
	changed := choice
	changed.BillingLaneID = "other"
	if _, err := RouteModelMetadata(c, changed); err == nil {
		t.Fatal("payer substitution was accepted")
	}
	changed = choice
	changed.RouteGeneration++
	if _, err := RouteModelMetadata(c, changed); err == nil {
		t.Fatal("route-generation substitution was accepted")
	}
}
