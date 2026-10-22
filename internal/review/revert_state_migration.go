package review

import "github.com/jeffpierce/gormlin/internal/ledger"

// RevertStateMigrationVersion widens the review_proposals state CHECK so the
// four revert lifetime states can be written durably.
//
// Migration 43 fixed the CHECK before revert existed. revert_control.go writes
// 'revert_queued', host.go writes 'reverting' and 'revert_uncertain',
// revert_execute.go writes 'reverted' and 'revert_uncertain', and
// revert_recovery.go settles back to 'reverted' or 'revert_uncertain'. Every one
// of those writes is refused by the migration 43 CHECK, so Revert this change
// cannot record its own outcome. The projection, the wire type in
// frontend/src/bridge/reviewWire.ts and ReviewPane already carry the states.
//
// SQLite cannot alter a CHECK in place and migration 43 is applied, so this is
// the ordinary rebuild. review_actions.proposal_id references review_proposals,
// and dropping a parent that still has child rows raises a deferred foreign key
// violation that a later rename cannot clear, so both tables are rebuilt in the
// order migration 22 established: build both replacements, drop the child first,
// drop the childless parent, then rename. Renaming the parent rewrites the
// replacement child's REFERENCES clause back to review_proposals, and PRAGMA
// foreign_key_check proves the result before the step commits.
const RevertStateMigrationVersion = 63

// RevertStateMigration is registered by host composition, like the other two
// review steps, so a consumer that does not compose review is not forced onto
// this version.
func RevertStateMigration() ledger.Migration {
	return ledger.Migration{Version: RevertStateMigrationVersion, Name: "review-revert-states", SQL: []string{
		`PRAGMA defer_foreign_keys=ON`,
		`CREATE TABLE review_proposals_revert (
		 sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		 proposal_id TEXT NOT NULL UNIQUE,
		 principal_id TEXT NOT NULL,
		 run_id TEXT NOT NULL, task_id TEXT NOT NULL, attempt_id TEXT NOT NULL,
		 operation_id TEXT NOT NULL, tool_call_id TEXT NOT NULL,
		 request_digest TEXT NOT NULL, identity_json TEXT NOT NULL,
		 intent TEXT NOT NULL, snapshot_json TEXT NOT NULL,
		 state TEXT NOT NULL CHECK(state IN ('proposed','changes_requested','approved','landing','landed','failed','uncertain',
		  'revert_queued','reverting','reverted','revert_uncertain')),
		 revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL,
		 projection_json TEXT NOT NULL DEFAULT '',
		 UNIQUE(operation_id,tool_call_id)
		)`,
		`INSERT INTO review_proposals_revert(sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
		 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json)
		 SELECT sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
		 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json
		 FROM review_proposals ORDER BY sequence`,
		`CREATE TABLE review_actions_revert (
		 task_id TEXT PRIMARY KEY, command_id TEXT NOT NULL, principal_id TEXT NOT NULL,
		 proposal_id TEXT NOT NULL REFERENCES review_proposals_revert(proposal_id), request_digest TEXT NOT NULL,
		 action TEXT NOT NULL, request_json TEXT NOT NULL, state TEXT NOT NULL,
		 receipt_json TEXT NOT NULL DEFAULT '{}', error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
		 updated_at TEXT NOT NULL, UNIQUE(principal_id,command_id))`,
		`INSERT INTO review_actions_revert(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,
		 receipt_json,error,created_at,updated_at)
		 SELECT task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,
		 receipt_json,error,created_at,updated_at FROM review_actions`,
		`DROP TABLE review_actions`,
		`DROP TABLE review_proposals`,
		`ALTER TABLE review_proposals_revert RENAME TO review_proposals`,
		`ALTER TABLE review_actions_revert RENAME TO review_actions`,
		`CREATE INDEX review_proposals_run ON review_proposals(principal_id,run_id,sequence)`,
		`CREATE INDEX review_actions_queue ON review_actions(state,created_at)`,
		`PRAGMA foreign_key_check`,
	}}
}
