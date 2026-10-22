package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const DAGGoalSourceMigrationVersion = 98

// DAGGoalSourceMigration retains the exact Jobs source for delegated goal
// selections, including GUI-created runs which have no caller operation.
func DAGGoalSourceMigration() ledger.Migration {
	return ledger.Migration{Version: DAGGoalSourceMigrationVersion, Name: "goal-operation-dag-source", SQL: []string{
		`CREATE TABLE goal_operation_dag_sources (
		 operation_id TEXT PRIMARY KEY,
		 run_id TEXT NOT NULL,
		 task_id TEXT NOT NULL,
		 attempt_id TEXT NOT NULL,
		 work_origin_id TEXT NOT NULL,
		 caller_operation_id TEXT NULL,
		 caller_tool_call_id TEXT NOT NULL,
		 caller_request_digest TEXT NOT NULL,
		 parent_conversation_id TEXT NOT NULL,
		 parent_standing_agent_id TEXT NOT NULL,
		 captured_at TEXT NOT NULL,
		 CHECK((caller_operation_id IS NULL AND caller_tool_call_id='' AND caller_request_digest='') OR
		       (caller_operation_id IS NOT NULL AND caller_tool_call_id<>'' AND length(caller_request_digest)=64))
		)`,
	}}
}
