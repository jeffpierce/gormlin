package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const ChildStopMigrationVersion = 27

// ChildStopMigration owns one immutable stop intent per child origin. The host
// composition registers this migration after work execution (migration 26).
func ChildStopMigration() ledger.Migration {
	return ledger.Migration{Version: ChildStopMigrationVersion, Name: "conversation-child-stop", SQL: []string{
		`CREATE TABLE child_stop_intents (
   stop_id TEXT PRIMARY KEY,
   operation_id TEXT NOT NULL UNIQUE,
   receipt_id TEXT NOT NULL UNIQUE,
   child_work_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
   producer_key TEXT NOT NULL,
   command_id TEXT NOT NULL UNIQUE,
   producer_revision INTEGER NOT NULL,
   request_digest TEXT NOT NULL,
   request_json TEXT NOT NULL,
   receipt_json TEXT NOT NULL,
   created_at TEXT NOT NULL,
   UNIQUE(producer_key, child_work_origin_id)
  )`,
		`CREATE INDEX child_stop_intents_producer_idx ON child_stop_intents(producer_key,child_work_origin_id)`,
	}}
}
