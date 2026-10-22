package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 68, Name: "principal-model-choice-defaults", SQL: []string{
		`CREATE TABLE model_choice_defaults (
			principal_id TEXT PRIMARY KEY,
			route_model_json TEXT NOT NULL,
			revision INTEGER NOT NULL CHECK(revision>0),
			updated_at TEXT NOT NULL
		)`,
	}})
}
