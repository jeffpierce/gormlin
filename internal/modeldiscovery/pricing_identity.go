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
	if a == nil || a.db == nil {
		return nil, &Error{Cause: "authority_unavailable"}
	}
	pricingVendor, supported := seam.PricingSourceVendorID(vendor)
	if !supported {
		return []seam.PricingModelIdentity{}, nil
	}
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT o.metadata_json,s.models_json FROM route_model_discovery_scopes s
		JOIN route_model_discovery_observations o ON o.sequence=s.success_sequence
		WHERE s.models_json IS NOT NULL ORDER BY o.sequence DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	registry := providerconfig.DefaultRegistry()
	seen := map[string]bool{}
	out := []seam.PricingModelIdentity{}
	for rows.Next() {
		var metadata, models string
		if err = rows.Scan(&metadata, &models); err != nil {
			return nil, err
		}
		observation, err := decodeRouteObservation(metadata)
		if err != nil {
			return nil, err
		}
		descriptor, known := registry.Lookup(string(observation.Route.RouteTypeID))
		routeVendor, routeSupported := seam.PricingSourceVendorID(descriptor.VendorID)
		if !known || !routeSupported || routeVendor != pricingVendor {
			continue
		}
		if err = attachRouteModels(observation, models); err != nil {
			return nil, err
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
	if err = rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].VendorModelID == out[j].VendorModelID {
			return out[i].DisplayName < out[j].DisplayName
		}
		return out[i].VendorModelID < out[j].VendorModelID
	})
	return out, nil
}

var _ seam.PricingModelInventory = (*Authority)(nil)
