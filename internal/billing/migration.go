package billing

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 107

// Migration adds immutable provider-scoped billing reports and refresh
// observations to the existing operational ledger.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "actual-provider-billing", SQL: []string{
		`CREATE TABLE billing_reports (
			report_id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			source_digest TEXT NOT NULL,
			window_start TEXT NOT NULL,
			window_end TEXT NOT NULL,
			observed_at TEXT NOT NULL,
			observed_ns INTEGER NOT NULL,
			previous_report_id TEXT NOT NULL,
			report_json TEXT NOT NULL,
			summary_json TEXT NOT NULL
		)`,
		`CREATE INDEX billing_reports_latest ON billing_reports(source_id, source_digest, window_start, window_end, observed_ns DESC, report_id DESC)`,
		`CREATE TRIGGER billing_reports_no_update BEFORE UPDATE ON billing_reports BEGIN SELECT RAISE(ABORT,'billing reports are immutable'); END`,
		`CREATE TRIGGER billing_reports_no_delete BEFORE DELETE ON billing_reports BEGIN SELECT RAISE(ABORT,'billing reports are immutable'); END`,
		`CREATE TABLE billing_observations (
			observation_id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			source_digest TEXT NOT NULL,
			window_start TEXT NOT NULL,
			window_end TEXT NOT NULL,
			attempted_at TEXT NOT NULL,
			attempted_ns INTEGER NOT NULL,
			state TEXT NOT NULL,
			reason TEXT NOT NULL,
			report_id TEXT NOT NULL
		)`,
		`CREATE INDEX billing_observations_latest ON billing_observations(source_id, source_digest, window_start, window_end, attempted_ns DESC, observation_id DESC)`,
		`CREATE TRIGGER billing_observations_no_update BEFORE UPDATE ON billing_observations BEGIN SELECT RAISE(ABORT,'billing observations are immutable'); END`,
		`CREATE TRIGGER billing_observations_no_delete BEFORE DELETE ON billing_observations BEGIN SELECT RAISE(ABORT,'billing observations are immutable'); END`,
	}}
}
