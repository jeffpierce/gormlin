package config

import (
	"errors"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Intended routes include operationally unavailable descriptors and settings.
// Compilation cannot erase a desired row from publication accounting.
func activeHandoffRoutes(state *ProviderState) (map[string]int, error) {
	if state == nil {
		return nil, errors.New("provider state missing")
	}
	vendors, accounts := map[string]bool{}, map[string]bool{}
	for _, v := range state.Desired.Vendors {
		vendors[v.ID] = v.Enabled
	}
	for _, a := range state.Desired.Accounts {
		accounts[a.ID] = a.Enabled && vendors[a.VendorID]
	}
	routes := make(map[string]int, len(state.Desired.Routes))
	for _, route := range state.Desired.Routes {
		if !route.Enabled || !accounts[route.AccountID] {
			continue
		}
		generation := state.RouteGenerations[route.ID]
		if generation <= 0 {
			return nil, errors.New("intended route generation missing")
		}
		if _, exists := routes[route.ID]; exists {
			return nil, errors.New("intended route duplicated")
		}
		routes[route.ID] = generation
	}
	return routes, nil
}

// Published resources plus exact unavailable observations cover the same
// immutable desired graph. Availability changes no account, reference or payer.
func validateEnabledRouteSet(state *ProviderState, published []ProviderRouteKey, unavailable []providerruntime.RouteUnavailable, command seam.OpaqueID) error {
	want, err := activeHandoffRoutes(state)
	if err != nil {
		return configError(seam.CodeConfigConflict, "provider_handoff_projection", "The provider handoff does not match the intended provider graph.")
	}
	desired := map[string]providerconfig.Route{}
	for _, route := range state.Desired.Routes {
		desired[route.ID] = route
	}
	seen := map[string]bool{}
	for _, key := range published {
		id := string(key.RouteInstanceID)
		if want[id] != key.Generation || seen[id] {
			return handoffRouteSetFailure()
		}
		seen[id] = true
	}
	for _, row := range unavailable {
		id := string(row.RouteInstanceID)
		route, exists := desired[id]
		if !exists || seen[id] || want[id] != row.Generation || row.AccountID != seam.OpaqueID(route.AccountID) || row.RouteTypeID != seam.OpaqueID(route.TypeID) || row.CommandID != command || !validUnavailableObservation(row) {
			return handoffRouteSetFailure()
		}
		seen[id] = true
	}
	if len(want) != len(seen) {
		return handoffRouteSetFailure()
	}
	return nil
}

func handoffRouteSetFailure() error {
	return configError(seam.CodeConfigConflict, "provider_handoff_route_set", "The published and unavailable route identities do not cover the intended provider graph.")
}
func validUnavailableObservation(row providerruntime.RouteUnavailable) bool {
	if row.ObservedAt.IsZero() || !boundedCommandText(row.Message, 240) || row.Cause == "" || len(row.Cause) > 96 {
		return false
	}
	if len(row.ValidationRule) > 96 {
		return false
	}
	for _, c := range row.ValidationRule {
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	for _, c := range row.Cause {
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	switch row.Stage {
	case "credential_metadata", "credential_observe", "subject", "route_factory", "native_resources", "route_policy", "adapter_set":
		return true
	}
	return false
}
