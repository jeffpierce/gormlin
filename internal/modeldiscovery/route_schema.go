package modeldiscovery

import "github.com/jeffpierce/gormlin/internal/ledger"

// RouteMigration keeps route-only observations separate from v38 binding
// history. Both histories remain readable after a route loses its bindings.
func RouteMigration() ledger.Migration {
	return ledger.Migration{Version: 64, Name: "provider-route-model-discovery", SQL: []string{
		`CREATE TABLE route_model_discovery_observations (
		 sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		 observation_id TEXT NOT NULL UNIQUE,
		 scope_key TEXT NOT NULL,
		 metadata_json TEXT NOT NULL CHECK(length(metadata_json) <= 32768)
		)`,
		`CREATE INDEX route_model_discovery_observations_scope
		 ON route_model_discovery_observations(scope_key, sequence)`,
		`CREATE TABLE route_model_discovery_scopes (
		 scope_key TEXT PRIMARY KEY,
		 route_id TEXT NOT NULL, account_id TEXT NOT NULL, route_type_id TEXT NOT NULL,
		 route_generation INTEGER NOT NULL, configuration_revision INTEGER NOT NULL,
		 credential_reference TEXT NOT NULL,
		 latest_sequence INTEGER NOT NULL REFERENCES route_model_discovery_observations(sequence),
		 success_sequence INTEGER REFERENCES route_model_discovery_observations(sequence),
		 models_json TEXT CHECK(models_json IS NULL OR length(models_json) <= 8388608)
		)`,
		`CREATE INDEX route_model_discovery_scopes_route
		 ON route_model_discovery_scopes(route_id, account_id, route_type_id,
		 route_generation, configuration_revision, latest_sequence)`,
	}}
}
