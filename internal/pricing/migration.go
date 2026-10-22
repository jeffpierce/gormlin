package pricing

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 84

// Migration is registered by root host composition, never by package init.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "published-model-pricing", SQL: []string{
		`CREATE TABLE pricing_source_observations (fetch_id TEXT PRIMARY KEY, vendor_id TEXT NOT NULL, source_url TEXT NOT NULL, observed_at TEXT NOT NULL, state TEXT NOT NULL, content_sha256 TEXT NOT NULL DEFAULT '', parser_version TEXT NOT NULL DEFAULT '', effective_date TEXT NOT NULL DEFAULT '', snapshot_id TEXT NOT NULL DEFAULT '', failure_code TEXT NOT NULL DEFAULT '', failure_cause TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX pricing_fetch_latest ON pricing_source_observations(vendor_id,observed_at DESC,fetch_id)`,
		`CREATE TABLE pricing_snapshots (snapshot_id TEXT PRIMARY KEY, vendor_id TEXT NOT NULL, source_url TEXT NOT NULL, content_sha256 TEXT NOT NULL, observed_at TEXT NOT NULL, effective_date TEXT NOT NULL DEFAULT '', parser_version TEXT NOT NULL, calculation_version TEXT NOT NULL, currency TEXT NOT NULL)`,
		`CREATE INDEX pricing_snapshots_vendor ON pricing_snapshots(vendor_id,observed_at DESC,snapshot_id)`,
		`CREATE TABLE pricing_rates (snapshot_id TEXT NOT NULL REFERENCES pricing_snapshots(snapshot_id), ordinal INTEGER NOT NULL, rate_json TEXT NOT NULL, PRIMARY KEY(snapshot_id,ordinal))`,
		`CREATE TABLE pricing_estimates (estimate_id TEXT PRIMARY KEY, attempt_id TEXT NOT NULL, measurement_fingerprint TEXT NOT NULL DEFAULT '', idempotence_key TEXT NOT NULL DEFAULT '', account_id TEXT NOT NULL, route_instance_id TEXT NOT NULL, original_estimate_id TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, snapshot_id TEXT NOT NULL DEFAULT '', calculation_version TEXT NOT NULL, calculated_at TEXT NOT NULL, request_json TEXT NOT NULL, result_json TEXT NOT NULL)`,
		`CREATE INDEX pricing_estimates_attempt ON pricing_estimates(attempt_id,calculated_at,estimate_id)`,
		`CREATE UNIQUE INDEX pricing_estimates_observation ON pricing_estimates(attempt_id,idempotence_key,kind) WHERE idempotence_key<>''`,
	}}
}
