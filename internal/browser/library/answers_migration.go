package library

import "github.com/jeffpierce/gormlin/internal/ledger"

const AnswerMigrationVersion = 44

func AnswerMigration() ledger.Migration {
	return ledger.Migration{Version: AnswerMigrationVersion, Name: "browser-answer-references", SQL: []string{
		`CREATE TABLE browser_library_answers (answer_id TEXT PRIMARY KEY, tab_id TEXT NOT NULL, conversation_id TEXT NOT NULL, request_id TEXT NOT NULL UNIQUE, operation_id TEXT NOT NULL, observed_url TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE INDEX browser_library_answers_tab ON browser_library_answers(tab_id,created_at)`,
	}}
}

func init() { ledger.Register(AnswerMigration()) }
