package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// PolicyParkMigration is host-registered after the shared migration sequence.
// Historical terminal holds are not converted into pending work.
func PolicyParkMigration() ledger.Migration {
	return ledger.Migration{Version: 104, Name: "conversation-policy-parks", SQL: []string{
		`CREATE TABLE conversation_policy_parks (
		 park_id TEXT PRIMARY KEY,
		 principal_id TEXT NOT NULL,
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 attempt_id TEXT NOT NULL UNIQUE REFERENCES usage_attempts(attempt_id),
		 state TEXT NOT NULL CHECK(state IN ('parked','ready','resuming','resumed','cancel_requested','cancelled','superseded','settled')),
		 terminal_outcome TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision>0),
		 checkpoint_json TEXT NOT NULL, owner_json TEXT NOT NULL,
		 created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX conversation_policy_parks_active_operation
		 ON conversation_policy_parks(operation_id) WHERE state IN ('parked','ready','resuming','cancel_requested')`,
		`CREATE INDEX conversation_policy_parks_principal ON conversation_policy_parks(principal_id,park_id)`,
	}}
}
