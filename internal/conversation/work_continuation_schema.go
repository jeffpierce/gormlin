package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// WorkContinuationMigration adds ordered successor admissions without
// rewriting the original immutable work invocation row.
const WorkContinuationMigrationVersion = 77

func WorkContinuationMigration() ledger.Migration {
	return ledger.Migration{Version: WorkContinuationMigrationVersion, Name: "conversation-work-continuations", SQL: []string{
		`CREATE TABLE work_continuation_invocations (
			invocation_id TEXT PRIMARY KEY,
			work_origin_id TEXT NOT NULL REFERENCES work_origins(work_origin_id),
			sequence INTEGER NOT NULL,
			command_id TEXT NOT NULL UNIQUE,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			operation_id TEXT NOT NULL UNIQUE REFERENCES dispatch_intents(operation_id),
			previous_operation_id TEXT NOT NULL REFERENCES operations(operation_id),
			rollover_command_id TEXT NOT NULL REFERENCES conversation_context_rollovers(command_id),
			created_at TEXT NOT NULL,
			UNIQUE(work_origin_id,sequence)
		)`,
		`CREATE INDEX work_continuation_invocations_origin_idx ON work_continuation_invocations(work_origin_id,sequence)`,
	}}
}
