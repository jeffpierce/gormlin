package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// WakeAdmissionMigration is conversation-owned and registered by full host
// composition. Migration 20 remains immutable; this step rebuilds its origin
// table so wake origins can share the durable identity without child fields.
func WakeAdmissionMigration() ledger.Migration {
	return ledger.Migration{Version: 21, Name: "conversation-wake-admission", SQL: []string{
		`PRAGMA defer_foreign_keys=ON`,
		`ALTER TABLE work_origins RENAME TO work_origins_legacy`,
		`DROP INDEX work_origins_producer_origin_idx`,
		`DROP INDEX work_origins_parent_idx`,
		`CREATE TABLE work_origins_new (
			work_origin_id TEXT PRIMARY KEY,
			origin_kind TEXT NOT NULL DEFAULT 'child' CHECK(origin_kind IN ('child','wake')),
			producer_key TEXT NOT NULL,
			producer_kind TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			principal_id TEXT NOT NULL,
			standing_agent_id TEXT NOT NULL,
			producer_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			command_id TEXT NOT NULL,
			producer_revision INTEGER NOT NULL,
			parent_work_origin_id TEXT NULL REFERENCES work_origins_new(work_origin_id) DEFERRABLE INITIALLY DEFERRED,
			source_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			source_standing_agent_id TEXT NOT NULL,
			source_head_id TEXT NOT NULL,
			source_generation INTEGER NOT NULL,
			destination_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			destination_standing_agent_id TEXT NOT NULL,
			destination_head_id TEXT NOT NULL,
			destination_generation INTEGER NOT NULL,
			child_conversation_id TEXT NULL REFERENCES conversations(conversation_id),
			child_standing_agent_id TEXT NULL,
			child_head_id TEXT NULL,
			child_generation INTEGER NULL,
			root_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			config_revision INTEGER NOT NULL,
			request_digest TEXT NOT NULL,
			accepted_command_json TEXT NOT NULL,
			result_json TEXT NOT NULL,
			operation_id TEXT NOT NULL UNIQUE,
			trace_id TEXT NOT NULL,
			receipt_id TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL,
			CHECK((origin_kind='child' AND child_conversation_id IS NOT NULL AND child_standing_agent_id IS NOT NULL AND child_head_id IS NOT NULL AND child_generation IS NOT NULL) OR
				(origin_kind='wake' AND child_conversation_id IS NULL AND child_standing_agent_id IS NULL AND child_head_id IS NULL AND child_generation IS NULL)),
			UNIQUE(producer_key, command_id)
		)`,
		`INSERT INTO work_origins_new(
			work_origin_id,origin_kind,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
			command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
			destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
			child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
			request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
			SELECT work_origin_id,'child',producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
			command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
			destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
			child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
			request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at
			FROM work_origins_legacy`,
		`DROP TABLE work_origins_legacy`,
		`ALTER TABLE work_origins_new RENAME TO work_origins`,
		`CREATE INDEX work_origins_producer_origin_idx ON work_origins(producer_key, work_origin_id)`,
		`CREATE INDEX work_origins_parent_idx ON work_origins(parent_work_origin_id)`,
		`PRAGMA foreign_key_check`,
		`CREATE TABLE pending_wakes (
			work_origin_id TEXT PRIMARY KEY REFERENCES work_origins(work_origin_id),
			standing_agent_id TEXT NOT NULL REFERENCES standing_agents(standing_agent_id),
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			wake_sequence INTEGER NOT NULL CHECK(wake_sequence>0),
			state TEXT NOT NULL DEFAULT 'pending',
			provider_operation_id TEXT NULL,
			UNIQUE(conversation_id,wake_sequence)
		)`,
		`CREATE INDEX pending_wakes_target_sequence_idx ON pending_wakes(standing_agent_id,conversation_id,wake_sequence)`,
	}}
}
