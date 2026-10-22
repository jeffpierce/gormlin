package providergeneration

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 17

func init() {
	ledger.Register(ledger.Migration{Version: MigrationVersion, Name: "provider-generation-reservations", SQL: []string{
		"CREATE TABLE provider_generation_counters (route_instance_id TEXT PRIMARY KEY, account_id TEXT NOT NULL, route_type_id TEXT NOT NULL, generation INTEGER NOT NULL CHECK(generation > 0), updated_at TEXT NOT NULL)",
		"CREATE INDEX provider_generation_counters_identity ON provider_generation_counters(account_id,route_type_id)",
		"CREATE TABLE provider_generation_reservations (attempt_id TEXT PRIMARY KEY, request_digest TEXT NOT NULL, expected_config_revision INTEGER NOT NULL CHECK(expected_config_revision > 0), reservation_json TEXT NOT NULL, receipt_id TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL)",
		"CREATE INDEX provider_generation_reservations_revision ON provider_generation_reservations(expected_config_revision,created_at)",
	}})
}
