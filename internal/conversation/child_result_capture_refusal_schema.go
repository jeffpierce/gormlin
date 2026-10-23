package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const ChildResultCaptureRefusalMigrationVersion = 110

func ChildResultCaptureRefusalMigration() ledger.Migration {
	return ledger.Migration{Version: ChildResultCaptureRefusalMigrationVersion, Name: "conversation-child-result-capture-refusal", SQL: []string{
		`CREATE TABLE child_result_capture_refusals (
			refusal_id TEXT PRIMARY KEY,
			command_id TEXT NOT NULL UNIQUE,
			sequence INTEGER NOT NULL UNIQUE,
			child_work_origin_id TEXT NOT NULL REFERENCES work_origins(work_origin_id),
			producer_key TEXT NOT NULL,
			parent_conversation_id TEXT NOT NULL,
			child_json TEXT NOT NULL,
			parent_json TEXT NOT NULL,
			source_kind TEXT NOT NULL,
			source_receipt_id TEXT NOT NULL,
			source_json TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			cause_code TEXT NOT NULL,
			cause_type TEXT NOT NULL,
			cause_message TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(child_work_origin_id,source_kind,source_receipt_id)
		)`,
		`CREATE INDEX child_result_capture_refusals_parent_idx ON child_result_capture_refusals(parent_conversation_id,sequence)`,
	}}
}
