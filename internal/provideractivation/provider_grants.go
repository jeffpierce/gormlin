package provideractivation

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func (a *Authority) prepareProviderGrants(p *providerPreparation, projection config.ProviderProjection) error {
	d := p.command.Config.Desired
	for _, route := range activeProviderRoutes(d) {
		if err := providerconfig.RoutePreparationError(route, providerconfig.DefaultRegistry()); err != nil {
			if err := a.excludeProviderRoute(p, route, "route_policy", err); err != nil {
				return err
			}
		}
	}
	expected := map[string]bool{}
	for _, binding := range projection.Bindings {
		c := binding.Coordinate
		id := string(c.ModelBindingID)
		expected[id] = true
		route, _ := desiredRoute(d, string(c.RouteInstanceID))
		if _, excluded := p.command.Excluded[route.ID]; excluded {
			continue
		}
		if p.command.GrantRevisions[id] <= 0 {
			if err := a.excludeProviderRoute(p, route, "credential_metadata", failure("binding_grant_revision_missing")); err != nil {
				return err
			}
		}
	}
	for id := range p.command.GrantRevisions {
		if !expected[id] {
			return failure("binding_grant_set_mismatch")
		}
	}
	for id, revisions := range p.command.RouteGrantRevisions {
		route, found := desiredRoute(d, id)
		if !found {
			return failure("route_grant_set_mismatch")
		}
		if _, excluded := p.command.Excluded[id]; excluded {
			delete(p.command.RouteGrantRevisions, id)
			continue
		}
		valid := len(revisions) == len(route.Modes)
		for _, mode := range route.Modes {
			valid = valid && revisions[mode] > 0
		}
		if !valid || !route.Enabled || route.BillingLaneID == "" || enabledBindingCount(d.Bindings, id) != 0 {
			if err := a.excludeProviderRoute(p, route, "credential_metadata", failure("route_grant_set_mismatch")); err != nil {
				return err
			}
		}
	}
	for _, route := range activeProviderRoutes(d) {
		if _, excluded := p.command.Excluded[route.ID]; excluded {
			continue
		}
		_, _, policyErr := providerconfig.EffectiveRoutePolicy(route, d.Bindings)
		if policyErr != nil {
			if err := a.excludeProviderRoute(p, route, "route_policy", failure("route_policy_unresolved")); err != nil {
				return err
			}
			continue
		}
		if enabledBindingCount(d.Bindings, route.ID) == 0 && len(p.command.RouteGrantRevisions[route.ID]) == 0 {
			if err := a.excludeProviderRoute(p, route, "credential_metadata", failure("route_grant_revision_missing")); err != nil {
				return err
			}
		}
	}
	return nil
}
