package provideractivation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDecideProviderGenerationsReusesMetadataAndReservesRuntimeChanges(t *testing.T) {
	prior := generationDecisionFixture()
	snapshot := config.Snapshot{Revision: 9, Config: config.Config{Providers: &config.ProviderState{
		Desired: prior, RouteGenerations: map[string]int{"route-a": 17},
	}}}

	billingEdit := prior.DeepCopy()
	billingEdit.Accounts[0].PlanCreditPlan = string(seam.PlanCreditPro)
	billingEdit.Accounts[0].Label = "Provider A updated"
	billingEdit.Accounts[0].Shortname = "work"
	billing := decideProviderGenerations(snapshot, billingEdit, nil)
	if billing.reused != 1 || len(billing.reserve) != 0 || billing.generations["route-a"] != 17 {
		t.Fatalf("billing metadata changed route generation decision: %+v", billing)
	}

	credentialEdit := prior.DeepCopy()
	credentialEdit.Credentials[0].SourceID = "source-b"
	credential := decideProviderGenerations(snapshot, credentialEdit, nil)
	if len(credential.reserve) != 1 || credential.causes["route-a"] != "account_credential_changed" {
		t.Fatalf("credential source change was not isolated to its route: %+v", credential)
	}

	credentialMutation := decideProviderGenerations(snapshot, prior, []credentialauthority.ActivationPlan{{
		Target: credentialauthority.ResolveTarget{ReferenceID: "credential-a"}, RequalifyCurrent: true,
	}})
	if len(credentialMutation.reserve) != 1 || credentialMutation.causes["route-a"] != "credential_generation_changed" {
		t.Fatalf("credential generation change was not reserved: %+v", credentialMutation)
	}

	newRoute := prior.DeepCopy()
	newRoute.Routes = append(newRoute.Routes, providerconfig.Route{ID: "route-b", AccountID: "account-a", TypeID: "RT-OPENAI-API-HTTP", CredentialID: "credential-a", Enabled: true, Settings: []byte(`{"schema_version":1,"base_url":"https://api.example.test/v1"}`)})
	addition := decideProviderGenerations(snapshot, newRoute, nil)
	if addition.reused != 1 || len(addition.reserve) != 1 || addition.causes["route-b"] != "new_route" {
		t.Fatalf("new route reservation was not isolated: %+v", addition)
	}
}

func generationDecisionFixture() providerconfig.Desired {
	return providerconfig.Desired{
		Vendors:  []providerconfig.Vendor{{ID: "vendor-a", Enabled: true}},
		Accounts: []providerconfig.Account{{ID: "account-a", VendorID: "vendor-a", Label: "Provider A", Shortname: "personal", Enabled: true}},
		Credentials: []providerconfig.CredentialReference{{ID: "credential-a", AccountID: "account-a", SourceID: "source-a", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "route-a", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: "api-key"}}}},
		Routes: []providerconfig.Route{{ID: "route-a", AccountID: "account-a", TypeID: "RT-OPENAI-API-HTTP", CredentialID: "credential-a", Enabled: true,
			Settings: []byte(`{"schema_version":1,"base_url":"https://api.example.test/v1"}`)}},
	}
}
