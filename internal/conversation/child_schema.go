package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration 20 owns only conversation work origins and their immutable
// admission records. It deliberately creates no scheduler, wake, or outbox
// rows; those domains consume the accepted origin later.
const ChildAdmissionMigrationVersion = 20

func ChildAdmissionMigration() ledger.Migration {
	return ledger.Migration{Version: ChildAdmissionMigrationVersion, Name: "conversation-child-admission", SQL: []string{
		`CREATE TABLE work_origins (
			work_origin_id TEXT PRIMARY KEY,
			producer_key TEXT NOT NULL,
			producer_kind TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			principal_id TEXT NOT NULL,
			standing_agent_id TEXT NOT NULL,
			producer_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			command_id TEXT NOT NULL,
			producer_revision INTEGER NOT NULL,
			parent_work_origin_id TEXT NULL REFERENCES work_origins(work_origin_id),
			source_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			source_standing_agent_id TEXT NOT NULL,
			source_head_id TEXT NOT NULL,
			source_generation INTEGER NOT NULL,
			destination_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			destination_standing_agent_id TEXT NOT NULL,
			destination_head_id TEXT NOT NULL,
			destination_generation INTEGER NOT NULL,
			child_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			child_standing_agent_id TEXT NOT NULL,
			child_head_id TEXT NOT NULL,
			child_generation INTEGER NOT NULL,
			root_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			config_revision INTEGER NOT NULL,
			request_digest TEXT NOT NULL,
			accepted_command_json TEXT NOT NULL,
			result_json TEXT NOT NULL,
			operation_id TEXT NOT NULL UNIQUE,
			trace_id TEXT NOT NULL,
			receipt_id TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL,
			UNIQUE(producer_key, command_id)
		)`,
		`CREATE INDEX work_origins_producer_origin_idx ON work_origins(producer_key, work_origin_id)`,
		`CREATE INDEX work_origins_parent_idx ON work_origins(parent_work_origin_id)`,
	}}
}
