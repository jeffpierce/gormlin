package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Wave B shims. internal/hostmigrations still calls these three constructors;
// their tables are gone (the state is in-process in context_hub.go or in
// settings.json), so they carry no SQL. Wave C deletes them with the ledger.

const (
	ContextCheckpointMigrationVersion         = 74
	ContextRolloverMigrationVersion           = 75
	WindowConversationStateMigrationVersion   = 92
)

func ContextCheckpointMigration() ledger.Migration {
	return ledger.Migration{Version: ContextCheckpointMigrationVersion, Name: "conversation-context-checkpoints"}
}

func ContextRolloverMigration() ledger.Migration {
	return ledger.Migration{Version: ContextRolloverMigrationVersion, Name: "controlled-context-rollover"}
}

func WindowConversationStateMigration() ledger.Migration {
	return ledger.Migration{Version: WindowConversationStateMigrationVersion, Name: "primary-window-conversation-tabs"}
}
