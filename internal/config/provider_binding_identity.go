package config

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// bindingIdentity is the immutable part of identity-coordinates.v1. Route
// generation is intentionally absent: a replacement generation preserves the
// same binding coordinate.
type bindingIdentity struct {
	AccountID     string
	RouteID       string
	RouteTypeID   string
	VendorModelID string
	Mode          seam.ExecutionMode
	BillingLaneID string
}

// validateBindingIdentityHistory checks only IDs present in candidate against
// the live configuration: a model binding ID keeps its provider coordinate.
// Superseded configurations are not kept, so the check covers what is live now.
// An ID the candidate uses that the live configuration cannot resolve to one
// tuple is held conservatively.
func (a *Authority) validateBindingIdentityHistory(_ context.Context, candidate Config) error {
	want, err := bindingIdentities(candidate)
	if err != nil || len(want) == 0 {
		return err
	}
	live := a.Current().Config
	have, err := bindingIdentitiesFiltered(live, want)
	if err != nil {
		return err
	}
	if err := compareBindingIdentityHistory(want, have, map[string]bool{}); err != nil {
		a.log.Warn("model binding identity conflict", "module", "config", "cause", err.Error())
		return err
	}
	return nil
}

func compareBindingIdentityHistory(want, have map[string]bindingIdentity, ambiguous map[string]bool) error {
	for id, identity := range want {
		if ambiguous[id] {
			return bindingIdentityConflict(id, "model binding identity history is contradictory")
		}
		if prior, exists := have[id]; exists && !bindingIdentityCompatible(prior, identity) {
			return bindingIdentityConflict(id, "model binding ID is assigned to a different provider coordinate")
		}
	}
	return nil
}

func sameStableCoordinate(a, b bindingIdentity) bool {
	return a.AccountID == b.AccountID && a.RouteID == b.RouteID && a.RouteTypeID == b.RouteTypeID && a.Mode == b.Mode
}

func bindingIdentityCompatible(prior, candidate bindingIdentity) bool {
	if !sameStableCoordinate(prior, candidate) {
		return false
	}
	if prior.VendorModelID != "" && prior.VendorModelID != candidate.VendorModelID {
		return false
	}
	if prior.BillingLaneID != "" && prior.BillingLaneID != candidate.BillingLaneID {
		return false
	}
	return true
}

func bindingIdentities(c Config) (map[string]bindingIdentity, error) {
	return bindingIdentitiesFiltered(c, nil)
}

func bindingIdentitiesFiltered(c Config, interested map[string]bindingIdentity) (map[string]bindingIdentity, error) {
	out := map[string]bindingIdentity{}
	if c.Providers != nil {
		d := c.Providers.Desired
		routes := make(map[string]providerconfig.Route, len(d.Routes))
		for _, route := range d.Routes {
			routes[route.ID] = route
		}
		for _, binding := range d.Bindings {
			if interested != nil {
				if _, ok := interested[binding.ID]; !ok {
					continue
				}
			}
			route, ok := routes[binding.RouteID]
			if !ok {
				return nil, bindingIdentityConflict(binding.ID, "saved model binding route is missing")
			}
			out[binding.ID] = bindingIdentity{AccountID: route.AccountID, RouteID: route.ID, RouteTypeID: route.TypeID, VendorModelID: binding.VendorModelID, Mode: binding.Mode, BillingLaneID: binding.BillingLaneID}
		}
		return out, nil
	}
	for _, binding := range c.Bindings {
		id := string(binding.Coordinate.ModelBindingID)
		if id == "" {
			continue
		}
		if interested != nil {
			if _, ok := interested[id]; !ok {
				continue
			}
		}
		out[id] = bindingIdentity{AccountID: string(binding.Coordinate.AccountID), RouteID: string(binding.Coordinate.RouteInstanceID), RouteTypeID: string(binding.Coordinate.RouteTypeID), VendorModelID: binding.Coordinate.VendorModelID, Mode: binding.Coordinate.ExecutionMode}
	}
	return out, nil
}

func bindingIdentityConflict(id, reason string) error {
	return configError(seam.CodeConfigConflict, "model_binding_identity_conflict", fmt.Sprintf("Provider binding %q cannot be reused: %s.", id, reason))
}
