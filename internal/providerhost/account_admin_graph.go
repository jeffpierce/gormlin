package providerhost

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// accountBindingIDs is the set of model bindings carried by the account's
// routes.
func accountBindingIDs(d providerconfig.Desired, accountID string) map[string]bool {
	routes := map[string]bool{}
	for _, route := range d.Routes {
		if route.AccountID == accountID {
			routes[route.ID] = true
		}
	}
	out := map[string]bool{}
	for _, binding := range d.Bindings {
		if routes[binding.RouteID] {
			out[binding.ID] = true
		}
	}
	return out
}

// setAccountRoutesEnabled switches the account's routes with the account. A
// model-free route (an account whose models are chosen later in the chat
// panel) is planned from the route's own flag, so disabling only the account
// would leave a route the planner still prepares and the runtime never runs.
// Enable restores only routes that can run: a registered descriptor and
// stored settings. Every route it leaves off is returned with its cause, so
// the receipt never says "enabled" about a route that is not.
func setAccountRoutesEnabled(d *providerconfig.Desired, accountID string, enabled bool) []seam.ProviderAccountRouteNotice {
	registry := providerconfig.DefaultRegistry()
	left := []seam.ProviderAccountRouteNotice{}
	for i := range d.Routes {
		route := &d.Routes[i]
		if route.AccountID != accountID {
			continue
		}
		if !enabled {
			route.Enabled = false
			continue
		}
		cause := ""
		if _, ok := registry.Lookup(route.TypeID); !ok {
			cause = "route_type_not_registered"
		} else if len(route.Settings) == 0 {
			cause = "route_settings_missing"
		}
		if cause == "" {
			route.Enabled = true
			continue
		}
		left = append(left, seam.ProviderAccountRouteNotice{RouteInstanceID: route.ID, Label: route.Label, Cause: seam.ProviderAccountRouteNoticeCause(cause)})
	}
	return left
}

// clearAccountDefault clears the conversation default when it names one of
// the account's models. The default is cleared, never moved: moving it would
// pick a different payer for the operator.
func clearAccountDefault(d *providerconfig.Desired, accountID string) []seam.ProviderAccountNotice {
	if d.Defaults.Conversation == nil || !accountBindingIDs(*d, accountID)[d.Defaults.Conversation.BindingID] {
		return []seam.ProviderAccountNotice{}
	}
	d.Defaults.Conversation = nil
	return []seam.ProviderAccountNotice{seam.AccountNoticeDefaultCleared}
}

type removedAccount struct {
	notices   []seam.ProviderAccountNotice
	sourceIDs []string
}

// removeAccountGraph deletes one account and everything only it owns: routes,
// models, credential references, route generations, display entries, the
// payer lanes nothing else uses, and fallback steps that pointed at its
// models. Vendors stay; they are shared by every account of that vendor.
func removeAccountGraph(state *config.ProviderState, accountID string) removedAccount {
	d := &state.Desired
	out := removedAccount{notices: clearAccountDefault(d, accountID)}
	bindings := accountBindingIDs(*d, accountID)
	ownedLanes := map[string]bool{}
	for _, route := range d.Routes {
		if route.AccountID == accountID {
			ownedLanes[route.BillingLaneID] = true
		}
	}
	for _, binding := range d.Bindings {
		if bindings[binding.ID] {
			ownedLanes[binding.BillingLaneID] = true
		}
	}
	removedIDs := map[string]bool{accountID: true}
	for id := range bindings {
		removedIDs[id] = true
	}
	routes := d.Routes[:0]
	for _, route := range d.Routes {
		if route.AccountID == accountID {
			removedIDs[route.ID] = true
			delete(state.RouteGenerations, route.ID)
			continue
		}
		routes = append(routes, route)
	}
	d.Routes = routes
	kept := d.Bindings[:0]
	for _, binding := range d.Bindings {
		if !bindings[binding.ID] {
			kept = append(kept, binding)
		}
	}
	d.Bindings = kept
	refs := d.Credentials[:0]
	for _, ref := range d.Credentials {
		if ref.AccountID == accountID {
			removedIDs[ref.ID] = true
			out.sourceIDs = append(out.sourceIDs, ref.SourceID)
			continue
		}
		refs = append(refs, ref)
	}
	d.Credentials = refs
	accounts := d.Accounts[:0]
	for _, account := range d.Accounts {
		if account.ID != accountID {
			accounts = append(accounts, account)
		}
	}
	d.Accounts = accounts
	usedLanes := map[string]bool{}
	for _, route := range d.Routes {
		usedLanes[route.BillingLaneID] = true
	}
	for _, binding := range d.Bindings {
		usedLanes[binding.BillingLaneID] = true
	}
	lanes := d.BillingLanes[:0]
	for _, lane := range d.BillingLanes {
		if !ownedLanes[lane.ID] || usedLanes[lane.ID] {
			lanes = append(lanes, lane)
			continue
		}
		removedIDs[lane.ID] = true
	}
	d.BillingLanes = lanes
	if removeFallbackReferences(d, bindings) {
		out.notices = append(out.notices, seam.AccountNoticeFallbacksRemoved)
	}
	order := d.DisplayOrder[:0]
	for _, id := range d.DisplayOrder {
		if !removedIDs[id] {
			order = append(order, id)
		}
	}
	d.DisplayOrder = order
	return out
}

// removeFallbackReferences drops fallback steps whose target is gone and
// policies whose source is gone or that have no step left.
func removeFallbackReferences(d *providerconfig.Desired, removed map[string]bool) bool {
	changed := false
	policies := d.Fallbacks[:0]
	for _, policy := range d.Fallbacks {
		if removed[policy.From.BindingID] {
			changed = true
			continue
		}
		steps := policy.Ordered[:0]
		for _, step := range policy.Ordered {
			if removed[step.Target.BindingID] {
				changed = true
				continue
			}
			steps = append(steps, step)
		}
		policy.Ordered = steps
		if len(policy.Ordered) == 0 {
			changed = true
			continue
		}
		policies = append(policies, policy)
	}
	d.Fallbacks = policies
	return changed
}
