package library

import "github.com/jeffpierce/gormlin/internal/ledger"

// AnswerPalaceMigrationVersion owns the browser-side intent and receipt
// metadata. Palace content and its storage remain outside this database.
const AnswerPalaceMigrationVersion = 53

func init() {
	ledger.Register(ledger.Migration{Version: AnswerPalaceMigrationVersion, Name: "browser-answer-palace-intents", SQL: []string{
		`CREATE TABLE browser_library_answer_palace (
			answer_id TEXT PRIMARY KEY CHECK(length(answer_id)>0),
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			conversation_id TEXT NOT NULL CHECK(length(conversation_id)>0),
			operation_id TEXT NOT NULL CHECK(length(operation_id)>0),
			message_id TEXT NOT NULL CHECK(length(message_id)>0),
			source_key TEXT NOT NULL UNIQUE CHECK(length(source_key)=64),
			payload_digest TEXT NOT NULL CHECK(length(payload_digest)=64),
			database_name TEXT NOT NULL CHECK(length(database_name)>0),
			state TEXT NOT NULL CHECK(state IN('unsaved','pending','saved','failed','unavailable')),
			error_code TEXT NOT NULL DEFAULT '',
			error_text TEXT NOT NULL DEFAULT '',
			receipt_json TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX browser_library_answer_palace_principal ON browser_library_answer_palace(principal_id,updated_at)`,
	}})
}
