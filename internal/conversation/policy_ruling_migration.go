package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func PolicyRulingMigration() ledger.Migration {
	return ledger.Migration{Version: 105, Name: "conversation-policy-rulings", SQL: []string{
		`CREATE TABLE conversation_policy_rulings (
		 command_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL,
		 park_id TEXT NOT NULL REFERENCES conversation_policy_parks(park_id),
		 operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 action TEXT NOT NULL CHECK(action IN ('send_once','raise','cancel')),
		 request_digest TEXT NOT NULL, command_json TEXT NOT NULL, owner_json TEXT NOT NULL,
		 state TEXT NOT NULL CHECK(state IN ('pending','ready','resuming','resumed','still_held','cancel_requested','cancelled','superseded','failed','settled')),
		 terminal_outcome TEXT NOT NULL DEFAULT '',
		 config_command_id TEXT UNIQUE, config_receipt_id TEXT,
		 authorized_attempt_id TEXT UNIQUE REFERENCES usage_attempts(attempt_id),
		 replacement_park_id TEXT REFERENCES conversation_policy_parks(park_id),
		 cause TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX conversation_policy_rulings_active_park ON conversation_policy_rulings(park_id)
		 WHERE state IN ('pending','ready','resuming','cancel_requested')`,
		`CREATE TABLE conversation_policy_overrides (
		 operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 kind TEXT NOT NULL CHECK(kind IN ('count','time')), policy_id TEXT NOT NULL,
		 ruling_command_id TEXT NOT NULL REFERENCES conversation_policy_rulings(command_id),
		 config_command_id TEXT NOT NULL, config_revision TEXT NOT NULL, rule_json TEXT NOT NULL,
		 PRIMARY KEY(operation_id,kind,policy_id)
		)`,
		`CREATE TABLE conversation_policy_claims (
		 operation_id TEXT PRIMARY KEY REFERENCES dispatch_intents(operation_id),
		 claim_id TEXT NOT NULL UNIQUE,
		 endpoint_json TEXT NOT NULL,
		 revision INTEGER NOT NULL CHECK(revision>0),
		 claimed_at TEXT NOT NULL
		)`,
	}}
}
