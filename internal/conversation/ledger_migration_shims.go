package conversation

// Wave B shims. internal/hostmigrations still calls these three constructors;
// their tables are gone (the state is in-process in context_hub.go or in
// settings.json), so they carry no SQL. Wave C deletes them with the ledger.

const (
	ContextCheckpointMigrationVersion       = 74
	ContextRolloverMigrationVersion         = 75
	WindowConversationStateMigrationVersion = 92
)
