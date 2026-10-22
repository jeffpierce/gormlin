package modeldiscovery

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration is pure: composition owns registration in the complete migration
// sequence. Version 37 belongs to the DAG run Stop fence.
func Migration() ledger.Migration {
	return ledger.Migration{Version: 38, Name: "provider-model-discovery", SQL: []string{
		`CREATE TABLE model_discovery_observations (
		 sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		 observation_id TEXT NOT NULL UNIQUE,
		 scope_key TEXT NOT NULL,
		 metadata_json TEXT NOT NULL CHECK(length(metadata_json) <= 32768)
		)`,
		`CREATE INDEX model_discovery_observations_scope ON model_discovery_observations(scope_key, sequence)`,
		`CREATE TABLE model_discovery_scopes (
		 scope_key TEXT PRIMARY KEY,
		 route_id TEXT NOT NULL, account_id TEXT NOT NULL, route_type_id TEXT NOT NULL,
		 route_generation INTEGER NOT NULL, credential_reference TEXT NOT NULL,
		 credential_generation INTEGER NOT NULL,
		 latest_sequence INTEGER NOT NULL REFERENCES model_discovery_observations(sequence),
		 success_sequence INTEGER REFERENCES model_discovery_observations(sequence),
		 models_json TEXT CHECK(models_json IS NULL OR length(models_json) <= 8388608)
		)`,
		`CREATE INDEX model_discovery_scopes_route ON model_discovery_scopes
		 (route_id, account_id, route_type_id, route_generation, latest_sequence)`,
	}}
}
