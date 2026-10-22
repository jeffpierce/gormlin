package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// WakeStopMigration is registered by full host composition after the existing
// work/child-stop migrations. Earlier migrations remain byte-for-byte stable.
func WakeStopMigration() ledger.Migration {
	return ledger.Migration{Version: 57, Name: "conversation-wake-stop", SQL: []string{
		`CREATE TABLE wake_stop_intents (
  stop_id TEXT PRIMARY KEY,
  operation_id TEXT NOT NULL UNIQUE,
  receipt_id TEXT NOT NULL UNIQUE,
  wake_work_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
  producer_key TEXT NOT NULL,
  command_id TEXT NOT NULL UNIQUE,
  producer_revision INTEGER NOT NULL,
  request_digest TEXT NOT NULL,
  request_json TEXT NOT NULL,
  receipt_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  UNIQUE(producer_key,wake_work_origin_id)
 )`,
		`CREATE INDEX wake_stop_intents_producer_idx ON wake_stop_intents(producer_key,wake_work_origin_id)`,
	}}
}
