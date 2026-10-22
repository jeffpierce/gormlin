package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// QueuedSteerMigrationVersion extends the existing live-control command facts
// and adds the ordered working-turn journal. Queue lifecycle remains owned by
// live_control_commands; this migration adds no second queue authority.
const QueuedSteerMigrationVersion = 33

var queuedSteerMigrationSQL = []string{
	`ALTER TABLE live_control_commands ADD COLUMN queue_sequence INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE live_control_commands ADD COLUMN queue_boundary TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE live_control_commands ADD COLUMN delivery_usage_attempt_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE live_control_commands ADD COLUMN delivery_invocation_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE live_control_commands ADD COLUMN queued_at TEXT NULL`,
	`ALTER TABLE live_control_commands ADD COLUMN handed_at TEXT NULL`,
	`CREATE UNIQUE INDEX live_control_commands_queue_sequence_idx
		ON live_control_commands(operation_id,queue_sequence)
		WHERE action='steer' AND queue_sequence > 0`,
	`CREATE TABLE live_control_working_turns (
		operation_id TEXT NOT NULL,
		sequence INTEGER NOT NULL,
		role TEXT NOT NULL,
		content_json TEXT NOT NULL,
		source_usage_attempt_id TEXT NOT NULL DEFAULT '',
		control_links_json TEXT NOT NULL DEFAULT '[]',
		digest TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY(operation_id,sequence)
	)`,
	`CREATE INDEX live_control_working_turns_operation_idx
		ON live_control_working_turns(operation_id,sequence)`,
}

func init() {
	ledger.Register(ledger.Migration{
		Version: QueuedSteerMigrationVersion,
		Name:    "ordinary-queued-steer-working-turns",
		SQL:     queuedSteerMigrationSQL,
	})
}
