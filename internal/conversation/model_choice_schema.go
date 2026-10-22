package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 67, Name: "conversation-model-choices", SQL: []string{
		`CREATE TABLE conversation_model_choices (
			conversation_id TEXT PRIMARY KEY REFERENCES conversations(conversation_id),
			choice_json TEXT NOT NULL,
			effort TEXT NOT NULL DEFAULT '',
			revision INTEGER NOT NULL CHECK(revision>0),
			updated_at TEXT NOT NULL
		)`,
	}})
}
