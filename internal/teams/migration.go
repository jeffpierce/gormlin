package teams

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration returns the additive Teams domain step. The command join owns
// registration because ledger versions are global and process-wide.
const MigrationVersion = 41

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "teams-collaboration-authority", SQL: []string{
		`CREATE TABLE teams_messages (
			sequence INTEGER PRIMARY KEY AUTOINCREMENT,
			message_id TEXT NOT NULL UNIQUE,
			command_id TEXT NOT NULL UNIQUE,
			sender_id TEXT NOT NULL,
			channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent')),
			target_agent_id TEXT NULL,
			body TEXT NOT NULL,
			state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE teams_deliveries (
			delivery_id TEXT PRIMARY KEY,
			message_id TEXT NOT NULL REFERENCES teams_messages(message_id),
			target_agent_id TEXT NOT NULL,
			conversation_id TEXT NULL,
			target_json TEXT NULL,
			operation_id TEXT NULL,
			receipt_id TEXT NULL,
			state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
			error TEXT NULL,
			created_at TEXT NOT NULL,
			settled_at TEXT NULL,
			UNIQUE(message_id,target_agent_id)
		)`,
		`CREATE INDEX teams_deliveries_target ON teams_deliveries(target_agent_id,created_at)`,
		`CREATE TABLE teams_reads (
			principal_id TEXT NOT NULL,
			channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent')),
			target_agent_id TEXT NOT NULL DEFAULT '',
			last_sequence INTEGER NOT NULL CHECK(last_sequence>=0),
			updated_at TEXT NOT NULL,
			PRIMARY KEY(principal_id,channel_kind,target_agent_id)
		)`,
	}}
}
