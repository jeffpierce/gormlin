package modeldiscovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

func validRoute(route RouteCoordinate) bool {
	return boundedText(string(route.AccountID), 256, true) &&
		boundedText(string(route.RouteInstanceID), 256, true) &&
		boundedText(string(route.RouteTypeID), 256, true) &&
		boundedText(string(route.CredentialReference), 256, true) && route.RouteGeneration > 0
}

func routeScopeKey(route RouteCoordinate, revision uint64) string {
	// Credential generation is retained in each observation. Keeping the scope
	// on the route and reference lets a failed renewal remain visible without
	// treating an earlier successful generation as current.
	fields := []any{"route-v2", route.RouteInstanceID, route.AccountID, route.RouteTypeID,
		route.RouteGeneration, revision, route.CredentialReference}
	encoded, _ := json.Marshal(fields)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func validStoredRouteScope(observation *RouteObservation, route RouteCoordinate, scopeKey, observationScopeKey string,
	scopeRevision int64, readRevision uint64) bool {
	return observation != nil && scopeRevision > 0 && uint64(scopeRevision) <= readRevision &&
		observation.Route == route && observation.ConfigurationRevision == uint64(scopeRevision) &&
		routeScopeKey(observation.Route, observation.ConfigurationRevision) == scopeKey && observationScopeKey == scopeKey
}
