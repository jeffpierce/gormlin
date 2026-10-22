package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const ChildResultMigrationVersion = 25

// ChildResultMigration owns immutable outcome observations, capture aliases,
// and publication receipts. It does not alter migrations 1-24.
func ChildResultMigration() ledger.Migration {
	return ledger.Migration{Version: ChildResultMigrationVersion, Name: "conversation-child-result-capture", SQL: []string{
		`CREATE TABLE child_result_observations (
			result_id TEXT PRIMARY KEY,
			receipt_id TEXT NOT NULL UNIQUE,
			result_sequence INTEGER NOT NULL UNIQUE,
			child_work_origin_id TEXT NOT NULL REFERENCES work_origins(work_origin_id),
			producer_key TEXT NOT NULL,
			source_kind TEXT NOT NULL,
			source_operation_id TEXT NOT NULL,
			source_receipt_id TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			observation_json TEXT NOT NULL,
			source_digest TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(child_work_origin_id,source_kind,source_receipt_id)
		)`,
		`CREATE INDEX child_result_observations_pending_idx ON child_result_observations(producer_key,result_sequence)`,
		`CREATE TABLE child_result_captures (
			command_id TEXT PRIMARY KEY,
			result_id TEXT NOT NULL REFERENCES child_result_observations(result_id),
			producer_key TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE child_result_deliveries (
			result_id TEXT PRIMARY KEY REFERENCES child_result_observations(result_id),
			command_id TEXT NOT NULL UNIQUE,
			producer_key TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			wake_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
			publication_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
	}}
}
