package dag

import "github.com/jeffpierce/gormlin/internal/ledger"

// LogOutcomeMigration is registered by the host with the preceding cross-domain
// migrations, matching the other additions after the shared catalog.
func LogOutcomeMigration() ledger.Migration {
	return ledger.Migration{Version: 103, Name: "dag-log-observed-outcome", SQL: []string{
		`ALTER TABLE dag_logs ADD COLUMN outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','failed','cancelled','held','uncertain'))`,
	}}
}
