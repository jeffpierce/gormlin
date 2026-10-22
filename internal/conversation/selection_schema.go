package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration55 stores the GUI's last selection independently of agent routing.
func init() {
	ledger.Register(ledger.Migration{Version: 55, Name: "principal-conversation-selection", SQL: selectionMigrationSQL})
}

var selectionMigrationSQL = []string{
	`CREATE TABLE principal_conversation_selection (
		principal_id TEXT PRIMARY KEY REFERENCES conversation_principals(principal_id),
		conversation_id TEXT NULL REFERENCES conversations(conversation_id),
		revision INTEGER NOT NULL CHECK(revision>=0),
		updated_at TEXT NULL
	)`,
}
