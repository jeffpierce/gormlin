package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const WindowConversationStateMigrationVersion = 92

func WindowConversationStateMigration() ledger.Migration {
	return ledger.Migration{Version: WindowConversationStateMigrationVersion,
		Name: "primary-window-conversation-tabs", SQL: append([]string(nil), windowConversationStateMigrationSQL...)}
}

var windowConversationStateMigrationSQL = []string{
	`CREATE TABLE conversation_window_state (
		window_id TEXT PRIMARY KEY,
		principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
		window_slot TEXT NOT NULL,
		revision INTEGER NOT NULL CHECK(revision>=0),
		initialized INTEGER NOT NULL CHECK(initialized IN(0,1)),
		active_conversation_id TEXT NULL REFERENCES conversations(conversation_id),
		updated_at TEXT NULL,
		UNIQUE(principal_id,window_slot),
		UNIQUE(window_id,principal_id))`,
	`CREATE TABLE conversation_window_tabs (
		window_id TEXT NOT NULL REFERENCES conversation_window_state(window_id),
		position INTEGER NOT NULL CHECK(position>=0),
		conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		PRIMARY KEY(window_id,position),
		UNIQUE(window_id,conversation_id))`,
	`CREATE TABLE conversation_window_endpoints (
		endpoint_id TEXT NOT NULL,
		endpoint_generation INTEGER NOT NULL,
		window_id TEXT NOT NULL REFERENCES conversation_window_state(window_id),
		principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
		PRIMARY KEY(endpoint_id,endpoint_generation),
		FOREIGN KEY(endpoint_id) REFERENCES surface_endpoints(endpoint_id),
		FOREIGN KEY(window_id,principal_id) REFERENCES conversation_window_state(window_id,principal_id))`,
	`CREATE TABLE conversation_window_state_commands (
		principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
		command_id TEXT NOT NULL,
		window_id TEXT NOT NULL REFERENCES conversation_window_state(window_id),
		request_digest TEXT NOT NULL,
		receipt_id TEXT NOT NULL,
		result_json TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY(principal_id,command_id),
		UNIQUE(receipt_id),
		FOREIGN KEY(window_id,principal_id) REFERENCES conversation_window_state(window_id,principal_id))`,
}
