package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration 32 is the sole durable owner of live control commands and facts.
var liveControlMigrationSQL = []string{
	`CREATE TABLE live_control_commands (
		command_id TEXT PRIMARY KEY,
		receipt_id TEXT NOT NULL UNIQUE,
		control_operation_id TEXT NOT NULL UNIQUE,
		control_trace_id TEXT NOT NULL,
		principal_id TEXT NOT NULL,
		action TEXT NOT NULL,
		text TEXT NOT NULL,
		request_digest TEXT NOT NULL,
		actor_json TEXT NOT NULL,
		target_json TEXT NOT NULL,
		operation_id TEXT NOT NULL,
		usage_attempt_id TEXT NOT NULL,
		state TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		result_json TEXT NULL
	)`,
	`CREATE TABLE live_control_transitions (
		transition_id TEXT PRIMARY KEY,
		command_id TEXT NOT NULL REFERENCES live_control_commands(command_id),
		from_state TEXT NOT NULL,
		to_state TEXT NOT NULL,
		kind TEXT NOT NULL,
		digest TEXT NOT NULL,
		text TEXT NOT NULL,
		target_json TEXT NOT NULL,
		result_json TEXT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX live_control_commands_principal_idx
		ON live_control_commands(principal_id,operation_id,usage_attempt_id,created_at)`,
	`CREATE INDEX live_control_transitions_command_idx
		ON live_control_transitions(command_id,created_at)`,
}

func init() {
	ledger.Register(ledger.Migration{Version: 32, Name: "live-worker-controls", SQL: liveControlMigrationSQL})
}

// LiveControlMigrationSQL returns a copy so the migration owner cannot mutate
// this package's definition accidentally.
func LiveControlMigrationSQL() []string {
	return append([]string(nil), liveControlMigrationSQL...)
}
