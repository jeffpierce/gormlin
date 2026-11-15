package conversation

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobSourceUsesExactRouteModelWithoutBinding(t *testing.T) {
	descriptor, _ := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(descriptor.ID),
		RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 7,
		ConfigurationRevision: 9, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5",
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "observation",
	}, ObservationAt: time.Now().UTC()}
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "account", VendorID: descriptor.VendorID, Label: "Personal", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: descriptor.IntendedBillingClass}},
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}}}}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: descriptor.ID,
			CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}
	saved := config.Config{Providers: &config.ProviderState{Desired: desired, RouteGenerations: map[string]int{"route": 4}}}
	metadata, err := config.RouteModelMetadata(saved, choice.RouteModelIntent)
	if err != nil {
		t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{ConfigRevision: seam.ConfigRevisionInt(9)}, SelectedBinding: choice.BindingProjection(), SelectedRouteModel: &choice,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: metadata, CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration}}
	usage := seam.UsageAttribution{SelectedBinding: choice.BindingProjection(), SelectedRouteModel: &choice, Metadata: metadata,
		CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration}
	if err := compareAcceptedRouteModel(accepted, usage); err != nil {
		t.Fatalf("exact route-model job source refused: %v", err)
	}
	changed := usage
	other := choice
	other.ObservationID = "other-observation"
	changed.SelectedRouteModel = &other
	if err := compareAcceptedRouteModel(accepted, changed); err == nil {
		t.Fatal("job source accepted a different model observation")
	}
	changed = usage
	changed.Metadata.BillingLaneID = "other-payer"
	if err := compareAcceptedRouteModel(accepted, changed); err == nil {
		t.Fatal("job source accepted a different payer")
	}
	changedAccepted := accepted
	changedSnapshot := *accepted.ProviderSnapshot
	changedSnapshot.Metadata.BillingLaneID = "other-payer"
	changedAccepted.ProviderSnapshot = &changedSnapshot
	changed = usage
	changed.Metadata = changedSnapshot.Metadata
	if err := compareAcceptedRouteModel(changedAccepted, changed); err == nil {
		t.Fatal("job source accepted matching snapshot and usage for a different payer")
	}
}

func TestJobResultWakePreservesRouteModelWithoutBinding(t *testing.T) {
	choice := catalogRouteChoice()
	command := seam.WakeCreateCommand{CommandID: "command", ProducerRevision: 1,
		Source:      seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"},
		Destination: seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"},
		RouteModel:  &choice, ExpectedConfigRevision: choice.ConfigurationRevision, Input: seam.TextContent("result")}
	if !validWakeSelection(command) {
		t.Fatal("unbound route-model wake refused")
	}
	command.Binding.ModelBindingID = "historical-binding"
	if validWakeSelection(command) {
		t.Fatal("mixed binding and route-model wake accepted")
	}
}
