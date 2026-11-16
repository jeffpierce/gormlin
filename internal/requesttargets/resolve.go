package requesttargets

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveRequestTargets never contacts a provider. Only an explicit source-
// models command refreshes the retained inventory that this projection reads.
func (a *Authority) ResolveRequestTargets(ctx context.Context, config seam.ConfigView) seam.RequestTargetsView {
	out := seam.RequestTargetsView{ConfigRevision: config.Revision, Completeness: "complete", Targets: []seam.RequestTarget{}}
	if a == nil || a.topology == nil || a.inventory == nil {
		out.Completeness, out.Reason = "partial", "Current route/model inventory is unavailable; request targets may be incomplete."
		return appendSaved(out, config, nil)
	}
	topology, err := a.topology.ReadProviderTopology(ctx)
	if err != nil || topology.ConfigRevision != config.Revision {
		out.Completeness, out.Reason = "partial", "Current provider topology does not match saved request-limit configuration."
		return appendSaved(out, config, nil)
	}
	accounts := make(map[string]seam.ProviderTopologyAccount, len(topology.Accounts))
	lanes := make(map[string]seam.ProviderTopologyBillingLane, len(topology.BillingLanes))
	routeLabels := make(map[string]string, len(topology.Routes))
	resources := make(map[string]map[int]bool)
	for _, account := range topology.Accounts {
		accounts[account.ID] = account
	}
	for _, lane := range topology.BillingLanes {
		lanes[lane.ID] = lane
	}
	for _, route := range topology.Routes {
		routeLabels[route.ID] = route.Label
	}
	for _, resource := range topology.Resources {
		if resources[resource.RouteID] == nil {
			resources[resource.RouteID] = make(map[int]bool)
		}
		resources[resource.RouteID][resource.Generation] = resource.Active
	}
	unknown := 0
	seen := make(map[seam.RequestLimitScope]bool)
	for _, route := range topology.Routes {
		if !route.Enabled {
			continue
		}
		account, accountOK := accounts[route.AccountID]
		if accountOK && !account.Enabled {
			continue
		}
		lane, laneOK := lanes[route.BillingLaneID]
		if !accountOK || !laneOK || lane.IntendedClass == "" || len(route.Modes) == 0 || !resources[route.ID][route.Generation] {
			unknown++
			continue
		}
		coordinate := modeldiscovery.RouteCoordinate{AccountID: seam.OpaqueID(route.AccountID),
			RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID),
			RouteGeneration: route.Generation, CredentialReference: seam.CredentialReferenceID(route.CredentialID)}
		observation, readErr := a.inventory.ReadRoute(ctx, config.Revision, coordinate)
		if readErr != nil || !observation.Current || observation.Stale || observation.LastSuccess == nil ||
			observation.RequestedConfigurationRevision != config.Revision || observation.RequestedRoute != coordinate {
			unknown++
			continue
		}
		for _, model := range observation.LastSuccess.Models {
			if model.ID == "" {
				unknown++
				continue
			}
			label := model.DisplayName
			if label == "" {
				label = model.ID
			}
			if route.Label != "" && route.Label != account.Label {
				label += " · " + route.Label
			}
			for _, mode := range route.Modes {
				if !mode.Valid() {
					unknown++
					continue
				}
				scope := seam.RequestLimitScope{AccountID: account.ID, RouteInstanceID: route.ID,
					VendorModelID: model.ID, ExecutionMode: mode, BillingLaneID: lane.ID, IntendedClass: lane.IntendedClass}
				if seen[scope] {
					continue
				}
				seen[scope] = true
				out.Targets = append(out.Targets, seam.RequestTarget{Scope: scope, Label: label, AccountLabel: account.Label,
					Model: model.ID, ExecutionMode: mode, Observed: true,
					PricedPerToken: seam.PricedPerToken(account.VendorID, lane.IntendedClass)})
			}
		}
	}
	if unknown > 0 {
		out.Completeness = "partial"
		out.Reason = fmt.Sprintf("Current model inventory is unavailable or ambiguous for %d provider route or model target(s); request targets may be incomplete.", unknown)
	}
	return appendSaved(out, config, routeLabels)
}

func appendSaved(out seam.RequestTargetsView, config seam.ConfigView, routeLabels map[string]string) seam.RequestTargetsView {
	accountLabels := make(map[string]string, len(config.Accounts))
	vendors := make(map[string]string, len(config.Accounts))
	for _, account := range config.Accounts {
		vendors[account.AccountID] = account.VendorID
		label := account.Label
		if label == "" {
			label = account.Shortname
		}
		if label != "" {
			accountLabels[account.AccountID] = label
		}
	}
	seen := make(map[seam.RequestLimitScope]bool, len(out.Targets))
	for _, target := range out.Targets {
		seen[target.Scope] = true
	}
	for _, rule := range config.Rules {
		out = appendSavedScope(out, seen, accountLabels, routeLabels, vendors, rule.Scope)
	}
	for _, rule := range config.TimeRules {
		out = appendSavedScope(out, seen, accountLabels, routeLabels, vendors, rule.Scope)
	}
	for _, rule := range config.MoneyRules {
		out = appendSavedScope(out, seen, accountLabels, routeLabels, vendors, rule.Scope)
	}
	return out
}

func appendSavedScope(out seam.RequestTargetsView, seen map[seam.RequestLimitScope]bool,
	accountLabels, routeLabels, vendors map[string]string, scope seam.RequestLimitScope) seam.RequestTargetsView {
	if scope.ModelBindingID != "" || seen[scope] {
		return out
	}
	seen[scope] = true
	label := scope.VendorModelID
	if routeLabel := routeLabels[scope.RouteInstanceID]; routeLabel != "" {
		label += " · " + routeLabel
	}
	accountLabel := accountLabels[scope.AccountID]
	if accountLabel == "" {
		accountLabel = scope.AccountID
	}
	out.Targets = append(out.Targets, seam.RequestTarget{Scope: scope, Label: label,
		AccountLabel: accountLabel, Model: scope.VendorModelID, ExecutionMode: scope.ExecutionMode,
		PricedPerToken: seam.PricedPerToken(vendors[scope.AccountID], scope.IntendedClass)})
	return out
}
