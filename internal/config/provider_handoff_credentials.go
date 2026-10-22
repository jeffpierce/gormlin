package config

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Every published route needs its actual prepared credential. A reference used
// only by an unavailable route may still have committed preparation metadata;
// absent failed preparation is not a veto of another route's publication.
func validateCredentialSet(state *ProviderState, published []ProviderRouteKey, coordinates []ProviderCredentialCoordinate) error {
	active, err := activeHandoffRoutes(state)
	if err != nil {
		return credentialHandoffFailure()
	}
	routes := map[string]providerconfig.Route{}
	references := map[string]providerconfig.CredentialReference{}
	for _, route := range state.Desired.Routes {
		routes[route.ID] = route
	}
	for _, ref := range state.Desired.Credentials {
		references[ref.ID] = ref
	}
	permitted := map[string]ProviderCredentialCoordinate{}
	for id := range active {
		route := routes[id]
		ref, exists := references[route.CredentialID]
		// Missing or disabled credential identity remains route-local unavailable.
		// It cannot authorize an actual published resource or supplied coordinate.
		if !exists || !ref.Enabled || ref.AccountID != route.AccountID {
			continue
		}
		permitted[ref.ID] = ProviderCredentialCoordinate{CredentialReferenceID: seam.CredentialReferenceID(ref.ID), AccountID: seam.OpaqueID(ref.AccountID), SourceID: seam.OpaqueID(ref.SourceID)}
	}
	present := map[string]bool{}
	for _, coordinate := range coordinates {
		id := string(coordinate.CredentialReferenceID)
		want, exists := permitted[id]
		if !exists || present[id] || coordinate.AccountID != want.AccountID || coordinate.SourceID != want.SourceID {
			return credentialHandoffFailure()
		}
		present[id] = true
	}
	for _, key := range published {
		route, exists := routes[string(key.RouteInstanceID)]
		if !exists || !present[route.CredentialID] {
			return credentialHandoffFailure()
		}
	}
	return nil
}
func credentialHandoffFailure() error {
	return configError(seam.CodeConfigConflict, "provider_handoff_credential_set", "The prepared credential identity does not match the published routes and desired ownership.")
}
