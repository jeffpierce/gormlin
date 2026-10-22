package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProviderProjection is a compatibility view, never a runtime activation. Its
// coordinates and usage metadata are derived together from one desired graph.
// Holds must be qualified by the activation owner before any provider dispatch.
type ProviderProjection struct {
	Bindings []catalog.ModelBinding
	Metadata map[seam.OpaqueID]seam.UsageBindingMetadata
	Holds    []providerconfig.ValidationHold
}

// CompileProviderProjection joins normalized provider intent with route
// generations supplied by the runtime/configuration authority. Generations are
// not editable desired-state values and are never reset to embedded defaults.
// Only enabled entity chains enter the compatibility binding projection.
func CompileProviderProjection(desired providerconfig.Desired, generations map[string]int) (ProviderProjection, error) {
	return CompileProviderProjectionWithRegistry(desired, generations, providerconfig.DefaultRegistry())
}

// CompileProviderProjectionWithRegistry supports explicitly registered retained
// providers without extending a closed switch in configuration or accounting.
func CompileProviderProjectionWithRegistry(desired providerconfig.Desired, generations map[string]int, registry providerconfig.Registry) (ProviderProjection, error) {
	report := desired.ValidateStructure(registry)
	if !report.Valid() {
		first := report.Errors[0]
		return ProviderProjection{}, fmt.Errorf("provider configuration %s: %s", first.Path, first.Message)
	}
	accounts := make(map[string]providerconfig.Account, len(desired.Accounts))
	vendors := make(map[string]providerconfig.Vendor, len(desired.Vendors))
	routes := make(map[string]providerconfig.Route, len(desired.Routes))
	credentials := make(map[string]providerconfig.CredentialReference, len(desired.Credentials))
	lanes := make(map[string]providerconfig.BillingLane, len(desired.BillingLanes))
	for _, item := range desired.Accounts {
		accounts[item.ID] = item
	}
	for _, item := range desired.Vendors {
		vendors[item.ID] = item
	}
	for _, item := range desired.Routes {
		routes[item.ID] = item
	}
	for _, item := range desired.Credentials {
		credentials[item.ID] = item
	}
	for _, item := range desired.BillingLanes {
		lanes[item.ID] = item
	}
	for routeID, generation := range generations {
		if _, exists := routes[routeID]; !exists || generation <= 0 {
			return ProviderProjection{}, fmt.Errorf("route generation does not name a configured route and positive generation")
		}
	}
	projection := ProviderProjection{Bindings: []catalog.ModelBinding{},
		Metadata: make(map[seam.OpaqueID]seam.UsageBindingMetadata), Holds: append([]providerconfig.ValidationHold{}, report.Holds...)}
	for _, binding := range desired.Bindings {
		route := routes[binding.RouteID]
		account := accounts[route.AccountID]
		vendor := vendors[account.VendorID]
		credential := credentials[route.CredentialID]
		generation := generations[route.ID]
		coordinate := seam.BindingCoordinate{ModelBindingID: seam.OpaqueID(binding.ID),
			AccountID: seam.OpaqueID(account.ID), RouteInstanceID: seam.OpaqueID(route.ID),
			RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: generation,
			VendorModelID: binding.VendorModelID, ExecutionMode: binding.Mode}
		row := catalog.ModelBinding{Coordinate: coordinate, VendorModelStatus: "configured",
			Status: "configuration-projection-not-activation", Owner: "ConfigAuthority"}
		if selected, err := catalog.Binding(binding.ID); err == nil {
			// Only the selected catalog entries retain their protected tuples.
			// The actual stored generation is deliberately not compared to 1.
			protected := selected.Coordinate
			protected.RouteGeneration = generation
			if protected != coordinate {
				return ProviderProjection{}, fmt.Errorf("selected binding %s cannot be reassigned to another route or model", binding.ID)
			}
			row.SelectionOrder = selected.SelectionOrder
		}
		if !binding.Enabled || !route.Enabled || !account.Enabled || !vendor.Enabled || !credential.Enabled {
			continue
		}
		if generation <= 0 {
			return ProviderProjection{}, fmt.Errorf("enabled route %s has no authority-owned generation", route.ID)
		}
		descriptor, exists := registry.Lookup(route.TypeID)
		if !exists {
			continue
		}
		lane := lanes[binding.BillingLaneID]
		projection.Bindings = append(projection.Bindings, row)
		projection.Metadata[coordinate.ModelBindingID] = seam.UsageBindingMetadata{
			VendorID: vendor.ID, AccountLabel: account.Label, BillingLaneID: lane.ID,
			IntendedClass: lane.IntendedClass, ConfiguredAuthSource: descriptor.CredentialClass}
	}
	return projection, nil
}
