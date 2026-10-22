package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteModelMetadata qualifies a v2 model choice against one immutable provider
// configuration snapshot. Model-discovery provenance is recorded when available
// but does not gate admission; this reader owns account, route, credential,
// payer and mode facts.
func RouteModelMetadata(c Config, choice seam.RouteModelIntent) (seam.UsageBindingMetadata, error) {
	// This validates configuration-owned selection facts before runtime leasing.
	// The lease supplies the current credential generation; a model listing is
	// not required to know it or to make this route selectable.
	if c.Providers == nil || !choice.SelectionComplete() || choice.RouteGeneration <= 0 || choice.ConfigurationRevision == 0 {
		return seam.UsageBindingMetadata{}, fmt.Errorf("route model choice or provider graph is incomplete")
	}
	state := c.Providers
	desired := state.Desired
	var account *providerconfig.Account
	var route *providerconfig.Route
	var reference *providerconfig.CredentialReference
	var lane *providerconfig.BillingLane
	for i := range desired.Accounts {
		if desired.Accounts[i].ID == string(choice.AccountID) {
			account = &desired.Accounts[i]
		}
	}
	for i := range desired.Routes {
		if desired.Routes[i].ID == string(choice.RouteInstanceID) {
			route = &desired.Routes[i]
		}
	}
	for i := range desired.Credentials {
		if desired.Credentials[i].ID == string(choice.CredentialReference) {
			reference = &desired.Credentials[i]
		}
	}
	for i := range desired.BillingLanes {
		if desired.BillingLanes[i].ID == string(choice.BillingLaneID) {
			lane = &desired.BillingLanes[i]
		}
	}
	if account == nil || !account.Enabled || route == nil || !route.Enabled || reference == nil || !reference.Enabled || lane == nil ||
		route.AccountID != account.ID || route.TypeID != string(choice.RouteTypeID) ||
		route.CredentialID != reference.ID || reference.AccountID != account.ID ||
		state.RouteGenerations[route.ID] != choice.RouteGeneration {
		return seam.UsageBindingMetadata{}, fmt.Errorf("route model account, route or credential differs from configuration")
	}
	payer, modes, err := providerconfig.EffectiveRoutePolicy(*route, desired.Bindings)
	if err != nil || payer != lane.ID {
		return seam.UsageBindingMetadata{}, fmt.Errorf("route payer policy unresolved or changed")
	}
	allowed := false
	for _, mode := range modes {
		allowed = allowed || mode == choice.ExecutionMode
	}
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(route.TypeID)
	if !allowed || !ok || !descriptor.Allows(choice.ExecutionMode) || descriptor.VendorID != account.VendorID ||
		descriptor.IntendedBillingClass != lane.IntendedClass {
		return seam.UsageBindingMetadata{}, fmt.Errorf("route mode or vendor is not qualified")
	}
	credentialUse := false
	for _, use := range reference.Uses {
		if use.RouteID == route.ID {
			for _, mode := range use.Modes {
				credentialUse = credentialUse || mode == choice.ExecutionMode
			}
		}
	}
	if !credentialUse {
		return seam.UsageBindingMetadata{}, fmt.Errorf("credential does not authorize route mode")
	}
	return seam.UsageBindingMetadata{VendorID: account.VendorID, AccountLabel: account.Label,
		BillingLaneID: lane.ID, IntendedClass: lane.IntendedClass,
		ConfiguredAuthSource: descriptor.CredentialClass}, nil
}
