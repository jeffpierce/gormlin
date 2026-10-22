package main

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// canaryProviderState uses the embedded catalog for every identity and route
// descriptor, then supplies only non-secret inert settings and credential
// references. It never reads a credential source or activates a route.
func canaryProviderState() (config.ProviderState, error) {
	binding, err := catalog.FirstBinding()
	if err != nil {
		return config.ProviderState{}, fmt.Errorf("load canary binding metadata: %w", err)
	}
	account, err := catalog.AccountByID(string(binding.Coordinate.AccountID))
	if err != nil {
		return config.ProviderState{}, err
	}
	routeType, err := catalog.RouteTypeByID(string(binding.Coordinate.RouteTypeID))
	if err != nil {
		return config.ProviderState{}, err
	}
	credentialID := string(account.CredentialReferenceID)
	if credentialID == "" {
		credentialID = "canary-credential-reference"
	}
	sourceID := "canary-credential-source"
	settings := json.RawMessage(`{"schema_version":1,"base_url":"https://childcanary.invalid"}`)
	if descriptor, ok := providerconfig.DefaultRegistry().Lookup(routeType.RouteTypeID); ok && descriptor.Settings == providerconfig.SettingsProcess {
		settings = json.RawMessage(`{"schema_version":1,"executable":"childcanary-inert"}`)
	}
	desired := providerconfig.Desired{
		SchemaVersion: providerconfig.SchemaVersion,
		Vendors:       []providerconfig.Vendor{{ID: routeType.VendorID, Label: "Canary vendor", Enabled: true}},
		Accounts:      []providerconfig.Account{{ID: account.AccountID, VendorID: routeType.VendorID, Label: "Canary account", Purpose: "developer witness", Enabled: true}},
		BillingLanes:  []providerconfig.BillingLane{{ID: account.BillingLaneID, Label: "Canary billing", IntendedClass: routeType.IntendedBillingLane}},
		Credentials:   []providerconfig.CredentialReference{{ID: credentialID, AccountID: account.AccountID, SourceID: sourceID, Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: string(binding.Coordinate.RouteInstanceID), Modes: []seam.ExecutionMode{binding.Coordinate.ExecutionMode}, ExpectedCredentialClass: routeType.CredentialClass}}}},
		Routes:        []providerconfig.Route{{ID: string(binding.Coordinate.RouteInstanceID), AccountID: account.AccountID, TypeID: routeType.RouteTypeID, CredentialID: credentialID, Label: "Canary route", Enabled: true, Settings: settings}},
		Bindings:      []providerconfig.Binding{{ID: string(binding.Coordinate.ModelBindingID), RouteID: string(binding.Coordinate.RouteInstanceID), VendorModelID: binding.Coordinate.VendorModelID, Mode: binding.Coordinate.ExecutionMode, BillingLaneID: account.BillingLaneID, Label: "Canary binding", Enabled: true}},
		DisplayOrder:  []string{routeType.VendorID, account.AccountID, account.BillingLaneID, credentialID, string(binding.Coordinate.RouteInstanceID), string(binding.Coordinate.ModelBindingID)},
	}
	state, err := config.BuildProviderState(desired, map[string]int{string(binding.Coordinate.RouteInstanceID): binding.Coordinate.RouteGeneration}, providerconfig.DefaultRegistry())
	if err != nil {
		return config.ProviderState{}, fmt.Errorf("build normalized canary provider state: %w", err)
	}
	return state, nil
}

func bindingIntent(state config.ProviderState) (seam.WorkBindingIntent, uint64, error) {
	if state.Desired.SchemaVersion == 0 || len(state.Desired.Bindings) != 1 || len(state.Desired.Routes) != 1 || len(state.Desired.Accounts) != 1 || len(state.Desired.Credentials) != 1 || len(state.Desired.BillingLanes) != 1 {
		return seam.WorkBindingIntent{}, 0, fmt.Errorf("normalized canary provider state is incomplete")
	}
	b := state.Desired.Bindings[0]
	r := state.Desired.Routes[0]
	a := state.Desired.Accounts[0]
	c := state.Desired.Credentials[0]
	l := state.Desired.BillingLanes[0]
	_, ok := providerconfig.DefaultRegistry().Lookup(r.TypeID)
	if !ok {
		return seam.WorkBindingIntent{}, 0, fmt.Errorf("canary route descriptor %q is not registered", r.TypeID)
	}
	return seam.WorkBindingIntent{ModelBindingID: seam.OpaqueID(b.ID), AccountID: seam.OpaqueID(a.ID), RouteInstanceID: seam.OpaqueID(r.ID), RouteTypeID: seam.OpaqueID(r.TypeID), VendorModelID: b.VendorModelID, ExecutionMode: b.Mode, CredentialReferenceID: seam.CredentialReferenceID(c.ID), CredentialSourceID: seam.OpaqueID(c.SourceID), BillingLaneID: seam.OpaqueID(l.ID)}, 1, nil
}
