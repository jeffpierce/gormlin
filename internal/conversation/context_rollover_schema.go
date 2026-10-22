package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const ContextRolloverMigrationVersion = 75

// ContextRolloverMigration is intentionally not registered at init time. The
// application composition root owns the explicit version-75 registration.
func ContextRolloverMigration() ledger.Migration {
	return ledger.Migration{Version: ContextRolloverMigrationVersion, Name: "controlled-context-rollover", SQL: []string{
		`CREATE TABLE conversation_context_rollovers (
		 command_id TEXT PRIMARY KEY, predecessor_conversation_id TEXT NOT NULL UNIQUE REFERENCES conversations(conversation_id),
		 request_json TEXT NOT NULL, request_digest TEXT NOT NULL, phase TEXT NOT NULL, cause TEXT NOT NULL DEFAULT '', trigger TEXT NOT NULL,
		 source_digest TEXT NOT NULL, source_operation_id TEXT NOT NULL DEFAULT '', prepared_session TEXT NOT NULL,
		 prepared_handoff TEXT NOT NULL, profile TEXT NOT NULL DEFAULT '', scope_json TEXT NOT NULL DEFAULT '',
		 writer_json TEXT NOT NULL, attachment_json TEXT NOT NULL, predecessor_json TEXT NOT NULL,
		 successor_json TEXT NULL, commit_json TEXT NULL, session_memory_ref TEXT NOT NULL DEFAULT '',
		 handoff_memory_ref TEXT NOT NULL DEFAULT '', bootstrap TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE conversation_context_bootstraps (
		 successor_conversation_id TEXT PRIMARY KEY REFERENCES conversations(conversation_id),
		 command_id TEXT NOT NULL UNIQUE REFERENCES conversation_context_rollovers(command_id),
		 content TEXT NOT NULL, created_at TEXT NOT NULL
		)`,
		`CREATE INDEX conversation_context_rollovers_pending ON conversation_context_rollovers(phase,created_at,command_id)`,
	}}
}
