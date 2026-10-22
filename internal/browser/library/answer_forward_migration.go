package library

import "github.com/jeffpierce/gormlin/internal/ledger"

// AnswerForwardMigrationVersion owns only the durable source-to-send link.
// The retained answer body remains in the conversation ledger.
const AnswerForwardMigrationVersion = 54

func init() {
	ledger.Register(ledger.Migration{Version: AnswerForwardMigrationVersion, Name: "browser-answer-forward-links", SQL: []string{
		`CREATE TABLE browser_library_answer_forwards (
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			source_conversation_id TEXT NOT NULL CHECK(length(source_conversation_id)>0),
			source_operation_id TEXT NOT NULL CHECK(length(source_operation_id)>0),
			source_message_id TEXT NOT NULL CHECK(length(source_message_id)>0),
			payload_digest TEXT NOT NULL CHECK(length(payload_digest)=64),
			answer_id TEXT NOT NULL CHECK(length(answer_id)>0) UNIQUE,
			destination_conversation_id TEXT NOT NULL CHECK(length(destination_conversation_id)>0),
			destination_standing_agent_id TEXT NOT NULL CHECK(length(destination_standing_agent_id)>0),
			destination_head_id TEXT NOT NULL CHECK(length(destination_head_id)>0),
			destination_generation INTEGER NOT NULL CHECK(destination_generation>=0),
			standing_route_id TEXT NOT NULL CHECK(length(standing_route_id)>0),
			standing_route_revision INTEGER NOT NULL CHECK(standing_route_revision>0),
			admitted_operation_id TEXT NOT NULL CHECK(length(admitted_operation_id)>0),
			admitted_at TEXT NOT NULL,
			PRIMARY KEY(principal_id,source_conversation_id,source_operation_id)
		)`,
		`CREATE INDEX browser_library_answer_forwards_principal ON browser_library_answer_forwards(principal_id,admitted_at)`,
	}})
}
