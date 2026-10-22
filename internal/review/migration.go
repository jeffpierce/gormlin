package review

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 43

// Host composition registers this after Teams41 and Browser42.
//
// This step is applied, so its SQL below is immutable. The state CHECK it
// declares predates revert: migration 63 (revert_state_migration.go) rebuilds
// the table to also accept revert_queued, reverting, reverted and
// revert_uncertain. Read that file, not this CHECK, for the current states.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "whole-change-review", SQL: []string{
		`CREATE TABLE review_proposals (
		 sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		 proposal_id TEXT NOT NULL UNIQUE,
		 principal_id TEXT NOT NULL,
		 run_id TEXT NOT NULL, task_id TEXT NOT NULL, attempt_id TEXT NOT NULL,
		 operation_id TEXT NOT NULL, tool_call_id TEXT NOT NULL,
		 request_digest TEXT NOT NULL, identity_json TEXT NOT NULL,
		 intent TEXT NOT NULL, snapshot_json TEXT NOT NULL,
		 state TEXT NOT NULL CHECK(state IN ('proposed','changes_requested','approved','landing','landed','failed','uncertain')),
		 revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL,
		 UNIQUE(operation_id,tool_call_id)
		)`,
		`CREATE INDEX review_proposals_run ON review_proposals(principal_id,run_id,sequence)`,
	}}
}
