package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 83

// Migration is registered by full host composition, never by package init.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "persistent-autonomous-goals", SQL: []string{
		`CREATE TABLE goals_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL CHECK(revision>0))`,
		`INSERT INTO goals_meta(singleton,revision) VALUES(1,1)`,
		`CREATE TABLE goals (goal_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, standing_agent_id TEXT NOT NULL, original_target_json TEXT NOT NULL, spec_json TEXT NOT NULL, state TEXT NOT NULL, blocker_json TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE INDEX goals_owner_list ON goals(principal_id,standing_agent_id,created_at,goal_id)`,
		`CREATE TABLE goal_commands (command_id TEXT PRIMARY KEY, digest TEXT NOT NULL, goal_id TEXT NOT NULL, receipt_id TEXT NOT NULL UNIQUE, receipt_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX goal_commands_by_goal ON goal_commands(goal_id,created_at,command_id)`,
		`CREATE TABLE goal_revisions (goal_id TEXT NOT NULL REFERENCES goals(goal_id), revision INTEGER NOT NULL, command_id TEXT NOT NULL REFERENCES goal_commands(command_id), spec_json TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(goal_id,revision))`,
		`CREATE TABLE goal_progress (sequence INTEGER PRIMARY KEY AUTOINCREMENT, goal_id TEXT NOT NULL REFERENCES goals(goal_id), revision INTEGER NOT NULL, command_id TEXT NOT NULL REFERENCES goal_commands(command_id), progress_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX goal_progress_history ON goal_progress(goal_id,sequence)`,
		`CREATE TABLE goal_continuation_decisions (decision_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), goal_revision INTEGER NOT NULL, boundary_operation_id TEXT NOT NULL, request_digest TEXT NOT NULL, decision_json TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(goal_id,goal_revision,boundary_operation_id))`,
		`CREATE TABLE goal_continuation_inbox_bindings (inbox_item_id TEXT PRIMARY KEY, decision_id TEXT NOT NULL REFERENCES goal_continuation_decisions(decision_id), goal_id TEXT NOT NULL REFERENCES goals(goal_id), goal_revision INTEGER NOT NULL, continuation_command_id TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE goal_usage_memberships (attempt_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), goal_revision INTEGER NOT NULL, work_role TEXT NOT NULL CHECK(work_role IN('primary','delegated')), linked_at TEXT NOT NULL)`,
		`CREATE INDEX goal_usage_by_goal ON goal_usage_memberships(goal_id,goal_revision,attempt_id)`,
		`CREATE TABLE goal_operation_snapshots (operation_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), goal_revision INTEGER NOT NULL, principal_id TEXT NOT NULL, standing_agent_id TEXT NOT NULL, conversation_id TEXT NOT NULL, work_role TEXT NOT NULL, parent_operation_id TEXT NOT NULL DEFAULT '', work_origin_id TEXT NOT NULL DEFAULT '', spec_json TEXT NOT NULL, captured_at TEXT NOT NULL)`,
		`CREATE INDEX goal_snapshot_by_goal ON goal_operation_snapshots(goal_id,goal_revision,operation_id)`,
		`CREATE TABLE goal_operation_selections (operation_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, standing_agent_id TEXT NOT NULL, conversation_id TEXT NOT NULL, work_role TEXT NOT NULL, explicit_goal_id TEXT NOT NULL DEFAULT '', explicit_goal_ids_json TEXT NOT NULL DEFAULT '[]', reason TEXT NOT NULL, captured_at TEXT NOT NULL)`,
		`CREATE TABLE goal_usage_unallocated (goal_id TEXT NOT NULL REFERENCES goals(goal_id), attempt_id TEXT NOT NULL, reason TEXT NOT NULL, observed_at TEXT NOT NULL, PRIMARY KEY(goal_id,attempt_id))`,
		`CREATE TABLE goal_child_origins (work_origin_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), goal_revision INTEGER NOT NULL, parent_operation_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'outstanding', linked_at TEXT NOT NULL, observed_at TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX goal_children_by_goal ON goal_child_origins(goal_id,goal_revision,work_origin_id)`,
		`CREATE TABLE goal_cancellation_observations (goal_id TEXT NOT NULL REFERENCES goals(goal_id), operation_id TEXT NOT NULL, state TEXT NOT NULL, cause TEXT NOT NULL DEFAULT '', observed_at TEXT NOT NULL, PRIMARY KEY(goal_id,operation_id))`,
		`CREATE TABLE goal_budget_observations (goal_id TEXT NOT NULL REFERENCES goals(goal_id), budget_id TEXT NOT NULL, observed_at TEXT NOT NULL, observation_json TEXT NOT NULL, PRIMARY KEY(goal_id,budget_id,observed_at))`,
	}}
}
