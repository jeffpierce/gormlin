package library

import "github.com/jeffpierce/gormlin/internal/ledger"

// Close is monotonic: a delayed record or stale library snapshot cannot reopen
// the same answer identity. A new Ask always creates a new identity.
func init() {
	ledger.Register(ledger.Migration{Version: 52, Name: "browser-answer-close-fences", SQL: []string{
		`CREATE TABLE browser_library_answer_closes (answer_id TEXT PRIMARY KEY CHECK(length(answer_id)>0))`,
	}})
}
