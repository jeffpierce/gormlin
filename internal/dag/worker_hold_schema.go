package dag

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() { ledger.Register(workerHoldMigration()) }

func workerHoldMigration() ledger.Migration {
	return ledger.Migration{Version: 31, Name: "dag-worker-holds", SQL: []string{
		`CREATE TABLE dag_holds (
			hold_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL UNIQUE,
			run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE,
			task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE,
			attempt_id TEXT NOT NULL REFERENCES dag_attempts(attempt_id) ON DELETE CASCADE,
			work_origin_id TEXT NOT NULL, operation_id TEXT NOT NULL, tool_call_id TEXT NOT NULL,
			principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			standing_agent_id TEXT NOT NULL, config_revision INTEGER NOT NULL, child_json TEXT NOT NULL,
			question TEXT NOT NULL, evidence TEXT NOT NULL, proposal_json TEXT NOT NULL DEFAULT '',
			request_digest TEXT NOT NULL, state TEXT NOT NULL, generation INTEGER NOT NULL CHECK(generation>0),
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
			UNIQUE(operation_id,tool_call_id))`,
		`CREATE INDEX dag_holds_principal_sequence ON dag_holds(principal_id,sequence)`,
		`CREATE INDEX dag_holds_attempt ON dag_holds(attempt_id,state)`,
		`CREATE TABLE dag_hold_rulings (
			hold_id TEXT PRIMARY KEY REFERENCES dag_holds(hold_id) ON DELETE CASCADE,
			ruling_id TEXT NOT NULL UNIQUE, receipt_id TEXT NOT NULL UNIQUE, command_id TEXT NOT NULL UNIQUE,
			action TEXT NOT NULL, reply TEXT NOT NULL DEFAULT '', proposal_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL, received_at TEXT)`,
		`CREATE TABLE dag_hold_commands (
			command_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			request_digest TEXT NOT NULL, request_json TEXT NOT NULL, mutation_json TEXT NOT NULL,
			trace_id TEXT NOT NULL, run_id TEXT NOT NULL, task_id TEXT NOT NULL, attempt_id TEXT NOT NULL,
			hold_id TEXT NOT NULL, action TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX dag_hold_commands_hold ON dag_hold_commands(hold_id,created_at)`,
	}}
}
