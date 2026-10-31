package modeldiscovery

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ExactPricingIdentities reads captured identity evidence only. It neither
// acquires a route lease nor starts a provider, refresh, or model registration.
// Historical successful scopes remain useful mapping provenance after a newer
// inventory observation, configuration edit, or temporarily unavailable route.
func (a *Authority) ExactPricingIdentities(ctx context.Context, vendor string) ([]seam.PricingModelIdentity, error) {
	if a == nil || a.homes == nil {
		return nil, &Error{Cause: "authority_unavailable"}
	}
	pricingVendor, supported := seam.PricingSourceVendorID(vendor)
	if !supported {
		return []seam.PricingModelIdentity{}, nil
	}
	registry := providerconfig.DefaultRegistry()
	seen := map[string]bool{}
	out := []seam.PricingModelIdentity{}
	m := &a.mem
	m.mu.Lock()
	scopes := make([]*routeScope, 0, len(m.routeScopes()))
	for _, sc := range m.routeScopes() {
		if sc.success != nil {
			scopes = append(scopes, sc)
		}
	}
	sort.Slice(scopes, func(i, j int) bool { return scopes[i].successSeq > scopes[j].successSeq })
	for _, sc := range scopes {
		observation := sc.success
		descriptor, known := registry.Lookup(string(observation.Route.RouteTypeID))
		routeVendor, routeSupported := seam.PricingSourceVendorID(descriptor.VendorID)
		if !known || !routeSupported || routeVendor != pricingVendor {
			continue
		}
		for _, model := range observation.Models {
			key := model.ID + "\x00" + model.DisplayName
			if model.ID == "" || model.DisplayName == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, seam.PricingModelIdentity{VendorID: pricingVendor, VendorModelID: model.ID,
				DisplayName: model.DisplayName, ObservationID: observation.ID})
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].VendorModelID == out[j].VendorModelID {
			return out[i].DisplayName < out[j].DisplayName
		}
		return out[i].VendorModelID < out[j].VendorModelID
	})
	return out, nil
}

var _ seam.PricingModelInventory = (*Authority)(nil)
