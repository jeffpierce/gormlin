package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const WorkOperatorStopMigrationVersion = 78

// WorkOperatorStopMigration adds an origin-scoped host stop fence for an
// already-admitted child. Registration belongs to host composition.
func WorkOperatorStopMigration() ledger.Migration {
	return ledger.Migration{Version: WorkOperatorStopMigrationVersion, Name: "conversation-work-operator-stop", SQL: []string{
		`CREATE TABLE work_operator_stop_intents (
			stop_id TEXT PRIMARY KEY,
			command_id TEXT NOT NULL UNIQUE,
			work_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
			producer_key TEXT NOT NULL,
			latest_operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
			invocation_sequence INTEGER NOT NULL,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(producer_key,work_origin_id)
		)`,
		`CREATE INDEX work_operator_stop_origin_idx ON work_operator_stop_intents(producer_key,work_origin_id)`,
	}}
}
