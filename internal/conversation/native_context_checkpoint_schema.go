package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const NativeContextCheckpointMigrationVersion = 76

// NativeContextCheckpointMigration is registered by the application root.
func NativeContextCheckpointMigration() ledger.Migration {
	return ledger.Migration{Version: NativeContextCheckpointMigrationVersion, Name: "native-context-compaction-checkpoints", SQL: []string{
		`CREATE TABLE conversation_native_context_checkpoints (
		 checkpoint_id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 head_id TEXT NOT NULL, generation INTEGER NOT NULL, created_by_operation_id TEXT NOT NULL,
		 source_receipt_id TEXT NOT NULL, checkpoint_json TEXT NOT NULL, created_at TEXT NOT NULL
		)`,
		`CREATE INDEX conversation_native_context_checkpoints_source
		 ON conversation_native_context_checkpoints(conversation_id,head_id,generation,source_receipt_id,created_at DESC,checkpoint_id DESC)`,
	}}
}
