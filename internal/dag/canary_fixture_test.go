package dag

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func canaryProviderState(t *testing.T) (config.ProviderState, seam.OpaqueID) {
	t.Helper()
	binding, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	account, err := catalog.AccountByID(string(binding.Coordinate.AccountID))
	if err != nil {
		t.Fatal(err)
	}
	routeType, err := catalog.RouteTypeByID(string(binding.Coordinate.RouteTypeID))
	if err != nil {
		t.Fatal(err)
	}
	credentialID := string(account.CredentialReferenceID)
	if credentialID == "" {
		credentialID = "dag-test-credential"
	}
	settings := json.RawMessage(`{"schema_version":1,"base_url":"https://dag-test.invalid"}`)
	desired := providerconfig.Desired{
		SchemaVersion: providerconfig.SchemaVersion,
		Vendors:       []providerconfig.Vendor{{ID: routeType.VendorID, Label: "DAG test vendor", Enabled: true}},
		Accounts:      []providerconfig.Account{{ID: account.AccountID, VendorID: routeType.VendorID, Label: "DAG test account", Purpose: "regression", Enabled: true}},
		BillingLanes:  []providerconfig.BillingLane{{ID: account.BillingLaneID, Label: "DAG test lane", IntendedClass: routeType.IntendedBillingLane}},
		Credentials:   []providerconfig.CredentialReference{{ID: credentialID, AccountID: account.AccountID, SourceID: "dag-test-source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: string(binding.Coordinate.RouteInstanceID), Modes: []seam.ExecutionMode{binding.Coordinate.ExecutionMode}, ExpectedCredentialClass: routeType.CredentialClass}}}},
		Routes:        []providerconfig.Route{{ID: string(binding.Coordinate.RouteInstanceID), AccountID: account.AccountID, TypeID: routeType.RouteTypeID, CredentialID: credentialID, Label: "DAG test route", Enabled: true, Settings: settings}},
		Bindings:      []providerconfig.Binding{{ID: string(binding.Coordinate.ModelBindingID), RouteID: string(binding.Coordinate.RouteInstanceID), VendorModelID: binding.Coordinate.VendorModelID, Mode: binding.Coordinate.ExecutionMode, BillingLaneID: account.BillingLaneID, Label: "DAG test binding", Enabled: true}},
		DisplayOrder:  []string{routeType.VendorID, account.AccountID, account.BillingLaneID, credentialID, string(binding.Coordinate.RouteInstanceID), string(binding.Coordinate.ModelBindingID)},
	}
	state, err := config.BuildProviderState(desired, map[string]int{string(binding.Coordinate.RouteInstanceID): binding.Coordinate.RouteGeneration}, providerconfig.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return state, seam.OpaqueID(binding.Coordinate.ModelBindingID)
}
