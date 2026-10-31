package provideractivation

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Automatic imports are retried by the startup owner. A user mutation instead
// keeps all affected routes all-or-nothing, even when the caller omitted targets.
func inferProviderTargets(cmd *ProviderCommand, prior config.Snapshot, automatic bool) {
	if automatic {
		cmd.TargetRoutes = nil
		return
	}
	targets := map[string]bool{}
	for _, id := range cmd.TargetRoutes {
		targets[id] = true
	}
	mutatedReferences, mutatedSources := map[string]bool{}, map[string]bool{}
	for _, plan := range cmd.Credentials {
		if providerCredentialMutation(plan) {
			mutatedReferences[plan.Target.ReferenceID] = true
			mutatedSources[plan.Target.SourceID] = true
		}
	}
	old := providerconfig.Desired{}
	if prior.Config.Providers != nil {
		old = prior.Config.Providers.Desired
	}
	for _, route := range cmd.Config.Desired.Routes {
		ref, _ := desiredCredential(cmd.Config.Desired, seam.CredentialReferenceID(route.CredentialID))
		if mutatedReferences[route.CredentialID] || mutatedSources[ref.SourceID] ||
			(route.Enabled && !sameProviderJSON(routeIntent(old, route.ID), routeIntent(cmd.Config.Desired, route.ID))) {
			targets[route.ID] = true
		}
	}
	cmd.TargetRoutes = cmd.TargetRoutes[:0]
	for id := range targets {
		cmd.TargetRoutes = append(cmd.TargetRoutes, id)
	}
	sort.Strings(cmd.TargetRoutes)
}

// Include the exact account, payer, reference and legacy binding intent; a
// changed dependency must not become a silent partial ApplyProviders mutation.
func routeIntent(d providerconfig.Desired, id string) []any {
	out := []any{}
	for _, route := range d.Routes {
		if route.ID != id {
			continue
		}
		out = append(out, route)
		for _, account := range d.Accounts {
			if account.ID == route.AccountID {
				out = append(out, account)
				for _, vendor := range d.Vendors {
					if vendor.ID == account.VendorID {
						out = append(out, vendor)
					}
				}
			}
		}
		for _, ref := range d.Credentials {
			if ref.ID == route.CredentialID {
				out = append(out, ref)
			}
		}
		for _, lane := range d.BillingLanes {
			if lane.ID == route.BillingLaneID {
				out = append(out, lane)
			}
		}
	}
	for _, binding := range d.Bindings {
		if binding.RouteID == id {
			out = append(out, binding)
		}
	}
	return out
}

func providerRouteTarget(cmd ProviderCommand, routeID string) bool {
	for _, id := range cmd.TargetRoutes {
		if id == routeID {
			return true
		}
	}
	return false
}
