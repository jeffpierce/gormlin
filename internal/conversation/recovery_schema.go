package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Version3 is already deployed. Missing historical request bodies stay NULL.
func init() {
	ledger.Register(ledger.Migration{Version: 4, Name: "native-attempt-recovery", SQL: []string{
		`ALTER TABLE provider_attempts ADD COLUMN command_json TEXT`,
		`ALTER TABLE provider_attempts ADD COLUMN authority_json TEXT`,
		`CREATE TABLE provider_recovery_events (
		 event_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL REFERENCES provider_attempts(operation_id),
		 conversation_id TEXT NOT NULL, head_id TEXT NOT NULL, generation INTEGER NOT NULL,
		 event_kind TEXT NOT NULL, observation_json TEXT NOT NULL, created_at TEXT NOT NULL,
		 action_command_id TEXT UNIQUE, result_json TEXT)`,
		`CREATE TABLE provider_recovery_grants (
		 conversation_id TEXT PRIMARY KEY, event_id TEXT NOT NULL REFERENCES provider_recovery_events(event_id),
		 head_id TEXT NOT NULL, generation INTEGER NOT NULL, binding_json TEXT NOT NULL,
		 credential_source TEXT NOT NULL, state TEXT NOT NULL, consumed_by TEXT)`,
	}})
}
