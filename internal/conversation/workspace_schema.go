package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const WorkspaceMigrationVersion = 49

func init() {
	ledger.Register(ledger.Migration{Version: WorkspaceMigrationVersion, Name: "conversation-workspace-selection", SQL: []string{
		`CREATE TABLE conversation_workspaces (
			conversation_id TEXT PRIMARY KEY REFERENCES conversations(conversation_id),
			workspace_revision INTEGER NOT NULL CHECK(workspace_revision>0),
			path TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
	}})
}
