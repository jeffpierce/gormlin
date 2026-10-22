package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const ContextCheckpointMigrationVersion = 74

func ContextCheckpointMigration() ledger.Migration {
	return ledger.Migration{Version: ContextCheckpointMigrationVersion, Name: "conversation-context-checkpoints", SQL: []string{
		`CREATE TABLE conversation_context_checkpoints (
			checkpoint_id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			covered_head_id TEXT NOT NULL,
			covered_generation INTEGER NOT NULL,
			working_operation_id TEXT NOT NULL DEFAULT '',
			covered_working_sequence INTEGER NOT NULL DEFAULT 0,
			source_working_revision INTEGER NOT NULL DEFAULT 0,
		source_digest TEXT NOT NULL,
			checkpoint_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX conversation_context_checkpoints_target
			ON conversation_context_checkpoints(conversation_id,covered_generation DESC,created_at DESC,checkpoint_id DESC)`,
	}}
}
