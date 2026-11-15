package main

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// Compare only the selected target graph, not unrelated settings or other
// providers. This never leases a route, reads credentials or contacts a daemon.
func sameLocalModelTarget(before, after config.Snapshot, id string) bool {
	a, ok := localModelTargetIdentity(before, id)
	b, current := localModelTargetIdentity(after, id)
	return ok && current && reflect.DeepEqual(a, b)
}

type localTargetIdentity struct {
	Binding                       providerconfig.Binding
	Route                         providerconfig.Route
	AccountID, VendorID           string
	AccountEnabled, VendorEnabled bool
	Generation                    int
	Credential                    providerconfig.CredentialReference
	Lane                          providerconfig.BillingLane
}

func localModelTargetIdentity(snapshot config.Snapshot, id string) (localTargetIdentity, bool) {
	var out localTargetIdentity
	if snapshot.Config.Providers == nil {
		return out, false
	}
	state, _, err := config.ValidateProviderState(snapshot.Config.Providers.DeepCopy(), providerconfig.DefaultRegistry())
	if err != nil {
		return out, false
	}
	for _, binding := range state.Desired.Bindings {
		if binding.ID == id {
			out.Binding = binding
			out.Binding.Label = ""
			break
		}
	}
	if out.Binding.ID == "" {
		return out, false
	}
	for _, route := range state.Desired.Routes {
		if route.ID == out.Binding.RouteID {
			out.Route = route
			out.Route.Label = ""
			break
		}
	}
	if out.Route.ID == "" {
		return out, false
	}
	out.Generation = state.RouteGenerations[out.Route.ID]
	for _, account := range state.Desired.Accounts {
		if account.ID == out.Route.AccountID {
			out.AccountID, out.VendorID, out.AccountEnabled = account.ID, account.VendorID, account.Enabled
			break
		}
	}
	for _, vendor := range state.Desired.Vendors {
		if vendor.ID == out.VendorID {
			out.VendorEnabled = vendor.Enabled
			break
		}
	}
	for _, credential := range state.Desired.Credentials {
		if credential.ID == out.Route.CredentialID {
			out.Credential = credential
			break
		}
	}
	for _, lane := range state.Desired.BillingLanes {
		if lane.ID == out.Binding.BillingLaneID {
			out.Lane = lane
			out.Lane.Label = ""
			break
		}
	}
	return out, out.AccountID != ""
}
