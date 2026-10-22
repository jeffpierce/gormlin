package provideractivation

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type expectedPreparedRoute struct {
	id, typeID, class string
	mode              seam.ExecutionMode
}

// Prepared credentials cover enabled binding routes and enabled routes that
// intentionally have no model yet. Both have a credential and a route grant.
func expectedPreparedRoutes(desired providerconfig.Desired, bindings map[seam.OpaqueID]expectedProviderBinding) (map[seam.CredentialReferenceID]struct{}, map[seam.CredentialReferenceID][]expectedPreparedRoute, error) {
	bound := make(map[string][]expectedPreparedRoute, len(bindings))
	for _, binding := range bindings {
		id := string(binding.coordinate.RouteInstanceID)
		bound[id] = append(bound[id], expectedPreparedRoute{id: id, typeID: string(binding.coordinate.RouteTypeID),
			mode: binding.coordinate.ExecutionMode, class: binding.credentialClass})
	}
	references := make(map[seam.CredentialReferenceID]struct{})
	routes := make(map[seam.CredentialReferenceID][]expectedPreparedRoute)
	for _, route := range desired.Routes {
		boundRoutes := bound[route.ID]
		if !route.Enabled || (len(boundRoutes) == 0 && (route.BillingLaneID == "" || enabledBindingCount(desired.Bindings, route.ID) != 0)) {
			continue
		}
		ref := seam.CredentialReferenceID(route.CredentialID)
		credential, ok := desiredCredential(desired, ref)
		if !ok || !credential.Enabled || credential.AccountID != route.AccountID {
			return nil, nil, errorString("prepared_credential_graph_mismatch")
		}
		if len(boundRoutes) > 0 {
			routes[ref] = append(routes[ref], boundRoutes...)
			references[ref] = struct{}{}
			continue
		}
		if len(route.Modes) == 0 {
			return nil, nil, errorString("prepared_route_mode_missing")
		}
		for _, mode := range route.Modes {
			class, ok := credentialClass(credential, route.ID, mode)
			if !ok {
				return nil, nil, errorString("prepared_route_grant_mismatch")
			}
			routes[ref] = append(routes[ref], expectedPreparedRoute{id: route.ID, typeID: route.TypeID, mode: mode, class: class})
		}
		references[ref] = struct{}{}
	}
	return references, routes, nil
}

func compareCandidateRoutes(next config.Snapshot, actual providerruntime.CandidateSnapshot, desired providerconfig.Desired, prepared []*credentialauthority.PreparedCredential, excluded map[string]providerruntime.RouteUnavailable) error {
	expected := map[string]providerconfig.Route{}
	for _, route := range activeProviderRoutes(desired) {
		expected[route.ID] = route
	}
	if len(actual.Routes) != len(expected) {
		return errorString("runtime_route_set_mismatch")
	}
	views := map[seam.CredentialReferenceID]credentialauthority.PreparedBindingView{}
	for _, item := range prepared {
		view, err := item.BindingView()
		if err != nil {
			return errorString("prepared_binding_unavailable")
		}
		views[view.CredentialReference] = view
	}
	seen := map[string]bool{}
	for _, snapshot := range actual.Routes {
		id := string(snapshot.Key.RouteInstanceID)
		route, ok := expected[id]
		if !ok || seen[id] {
			return errorString("runtime_route_unexpected")
		}
		seen[id] = true
		view, ok := views[seam.CredentialReferenceID(route.CredentialID)]
		if !ok || snapshot.Key.Generation != next.Config.Providers.RouteGenerations[id] ||
			snapshot.AccountID != seam.OpaqueID(route.AccountID) || snapshot.RouteType != seam.OpaqueID(route.TypeID) ||
			snapshot.CredentialReference != view.CredentialReference || snapshot.CredentialGeneration != view.CredentialGeneration ||
			!sameExpiry(snapshot.CredentialExpiresAt, view.CredentialExpiresAt) {
			return errorString("runtime_route_identity_mismatch")
		}
	}
	if len(actual.Unavailable) != len(excluded) {
		return errorString("runtime_unavailable_set_mismatch")
	}
	seen = map[string]bool{}
	for _, row := range actual.Unavailable {
		id := string(row.RouteInstanceID)
		expected, ok := excluded[id]
		route, found := desiredRoute(next.Config.Providers.Desired, id)
		if !ok || !found || seen[id] || row.RouteInstanceID != expected.RouteInstanceID ||
			row.AccountID != seam.OpaqueID(route.AccountID) || row.RouteTypeID != seam.OpaqueID(route.TypeID) ||
			row.Generation != expected.Generation || row.Stage != expected.Stage || row.Cause != expected.Cause ||
			row.Message != expected.Message || row.CommandID != expected.CommandID || !row.ObservedAt.Equal(expected.ObservedAt) {
			return errorString("runtime_unavailable_identity_mismatch")
		}
		seen[id] = true
	}
	return nil
}
