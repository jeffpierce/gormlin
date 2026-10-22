package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const NativeContextCompactionIntentMigrationVersion = 79

// NativeContextCompactionIntentMigration is registered by the application root.
func NativeContextCompactionIntentMigration() ledger.Migration {
	return ledger.Migration{Version: NativeContextCompactionIntentMigrationVersion, Name: "native-context-compaction-intents", SQL: []string{
		`CREATE TABLE conversation_native_context_compaction_intents (
		 operation_id TEXT PRIMARY KEY REFERENCES dispatch_intents(operation_id),
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 head_id TEXT NOT NULL, generation INTEGER NOT NULL, source_receipt_id TEXT NOT NULL,
		 intent_json TEXT NOT NULL, state TEXT NOT NULL,
		 cause_json TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		 CHECK(state IN ('pending','unknown','refused_no_effect','confirmed'))
		)`,
		`CREATE UNIQUE INDEX conversation_native_context_compaction_unresolved_source
		 ON conversation_native_context_compaction_intents(conversation_id,head_id,generation,source_receipt_id)
		 WHERE state IN ('pending','unknown')`,
		`CREATE INDEX conversation_native_context_compaction_history
		 ON conversation_native_context_compaction_intents(conversation_id,head_id,generation,created_at DESC,operation_id DESC)`,
	}}
}
