package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveRouteModelIntent resolves a stable selection against one current
// configuration snapshot. Runtime leasing owns the actual credential generation;
// retained observations remain provenance, never model eligibility.
func ResolveRouteModelIntent(snapshot Snapshot, selected seam.RouteModelIntent) (seam.RouteModelIntent, error) {
	if snapshot.Config.Providers == nil {
		return selected, fmt.Errorf("provider graph unavailable")
	}
	state := snapshot.Config.Providers
	var route *providerconfig.Route
	for i := range state.Desired.Routes {
		if state.Desired.Routes[i].ID == string(selected.RouteInstanceID) {
			route = &state.Desired.Routes[i]
			break
		}
	}
	if route == nil || !route.Enabled || route.AccountID != string(selected.AccountID) || route.TypeID != string(selected.RouteTypeID) {
		return selected, fmt.Errorf("selected route unavailable")
	}
	selected.ConfigurationRevision = snapshot.Revision
	selected.RouteGeneration = state.RouteGenerations[route.ID]
	previousCredential := selected.CredentialReference
	selected.CredentialReference = seam.CredentialReferenceID(route.CredentialID)
	if previousCredential != selected.CredentialReference {
		selected.ObservationID = ""
	}
	return selected, nil
}
