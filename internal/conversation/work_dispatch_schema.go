package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// WorkDispatchMigration owns only the immutable invocation association. It is
// composed by the host that also composes the work frame migrations.
const WorkDispatchMigrationVersion = 23

func WorkDispatchMigration() ledger.Migration {
	return ledger.Migration{Version: WorkDispatchMigrationVersion, Name: "conversation-work-dispatch", SQL: []string{
		`CREATE TABLE work_invocations (
			invocation_id TEXT PRIMARY KEY,
			work_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
			command_id TEXT NOT NULL UNIQUE,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			operation_id TEXT NOT NULL UNIQUE REFERENCES dispatch_intents(operation_id),
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX work_invocations_origin_idx ON work_invocations(work_origin_id)`,
	}}
}
