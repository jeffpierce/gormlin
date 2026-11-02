package providerhost

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func topologyRoutes(d providerconfig.Desired, generations map[string]int, diagnostics providerruntime.Diagnostics) []seam.ProviderTopologyRoute {
	accounts := map[string]providerconfig.Account{}
	vendors := map[string]bool{}
	for _, item := range d.Accounts {
		accounts[item.ID] = item
	}
	for _, item := range d.Vendors {
		vendors[item.ID] = item.Enabled
	}
	unavailable := map[seam.OpaqueID]providerruntime.RouteUnavailable{}
	for _, row := range diagnostics.Unavailable {
		unavailable[row.RouteInstanceID] = row
	}
	active := map[string]bool{}
	for _, resource := range diagnostics.Resources {
		if resource.Active && resource.Status == "active" && resource.Generation == generations[resource.RouteInstanceID] {
			active[resource.RouteInstanceID] = true
		}
	}
	out := make([]seam.ProviderTopologyRoute, 0, len(d.Routes))
	for _, item := range d.Routes {
		lane, modes, policyErr := providerconfig.EffectiveRoutePolicy(item, d.Bindings)
		if policyErr != nil {
			lane = item.BillingLaneID
			modes = append([]seam.ExecutionMode(nil), item.Modes...)
		}
		row := seam.ProviderTopologyRoute{ID: item.ID, AccountID: item.AccountID, TypeID: item.TypeID,
			CredentialID: item.CredentialID, BillingLaneID: lane, Modes: modes, Label: item.Label,
			Enabled: item.Enabled, Generation: generations[item.ID], Availability: "pending"}
		account, accountKnown := accounts[item.AccountID]
		vendorEnabled, vendorKnown := vendors[account.VendorID]
		failure, failed := unavailable[seam.OpaqueID(item.ID)]
		switch {
		case !item.Enabled || accountKnown && !account.Enabled || vendorKnown && !vendorEnabled:
			row.Availability = "disabled"
		case failed && failure.AccountID == seam.OpaqueID(item.AccountID) && failure.RouteTypeID == seam.OpaqueID(item.TypeID):
			row.Availability, row.UnavailableCause, row.UnavailableMessage = "unavailable", failure.Cause, failure.Message
			row.UnavailableAt = failure.ObservedAt.UTC().Format(time.RFC3339Nano)
		case !diagnostics.Closed && active[item.ID]:
			row.Availability = "active"
		}
		if item.TypeID == providerconfig.RouteTypeOpenAICompatHTTP {
			row.Compat = compatRouteView(item)
		}
		out = append(out, row)
	}
	return out
}
