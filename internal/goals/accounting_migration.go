package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const AccountingMigrationVersion = 85

// AccountingMigration is registered by host composition after migration 84.
func AccountingMigration() ledger.Migration {
	return ledger.Migration{Version: AccountingMigrationVersion, Name: "goal-completion-accounting", SQL: []string{
		`CREATE TABLE goal_completion_accounting_snapshots (snapshot_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), completion_receipt_id TEXT NOT NULL, goal_revision INTEGER NOT NULL, evidence_fingerprint TEXT NOT NULL, previous_snapshot_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL CHECK(state IN('provisional','settled')), reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, accounting_json TEXT NOT NULL, snapshot_json TEXT NOT NULL, UNIQUE(completion_receipt_id,evidence_fingerprint))`,
		`CREATE INDEX goal_accounting_by_receipt ON goal_completion_accounting_snapshots(completion_receipt_id,created_at,snapshot_id)`,
	}}
}
