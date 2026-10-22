package review

import "github.com/jeffpierce/gormlin/internal/ledger"

// RunSetMigration is registered only by host composition. Applied migrations
// remain immutable. Both FK-linked tables are rebuilt in the established order.
func RunSetMigration() ledger.Migration {
	return ledger.Migration{Version: 101, Name: "review-run-set-origin", SQL: []string{
		`PRAGMA defer_foreign_keys=ON`,
		`CREATE TABLE review_origin_sequence_watermark(seq INTEGER NOT NULL)`,
		`INSERT INTO review_origin_sequence_watermark SELECT seq FROM sqlite_sequence WHERE name='review_proposals'`,
		`CREATE TABLE review_proposals_origin (
		 sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		 proposal_id TEXT NOT NULL UNIQUE, principal_id TEXT NOT NULL, run_id TEXT NOT NULL,
		 task_id TEXT NULL, attempt_id TEXT NULL, operation_id TEXT NULL, tool_call_id TEXT NULL,
		 request_digest TEXT NOT NULL, identity_json TEXT NOT NULL,
		 intent TEXT NOT NULL, snapshot_json TEXT NOT NULL,
		 state TEXT NOT NULL CHECK(state IN ('proposed','changes_requested','approved','landing','landed','failed','uncertain',
		 'revert_queued','reverting','reverted','revert_uncertain','partially_landed','partially_reverted')),
		 revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL,
		 projection_json TEXT NOT NULL DEFAULT '',
		 origin_kind TEXT NOT NULL DEFAULT 'worker_proposal' CHECK(origin_kind IN ('worker_proposal','run_review_set')),
		 origin_json TEXT NOT NULL DEFAULT '{}',
		 CHECK((origin_kind='worker_proposal' AND task_id IS NOT NULL AND attempt_id IS NOT NULL AND operation_id IS NOT NULL AND tool_call_id IS NOT NULL)
		 OR (origin_kind='run_review_set' AND task_id IS NULL AND attempt_id IS NULL AND operation_id IS NULL AND tool_call_id IS NULL)),
		 UNIQUE(operation_id,tool_call_id))`,
		`INSERT INTO review_proposals_origin(sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
		 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json)
		 SELECT sequence,proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
		 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json FROM review_proposals ORDER BY sequence`,
		`CREATE TABLE review_actions_origin (
		 task_id TEXT PRIMARY KEY, command_id TEXT NOT NULL, principal_id TEXT NOT NULL,
		 proposal_id TEXT NOT NULL REFERENCES review_proposals_origin(proposal_id), request_digest TEXT NOT NULL,
		 action TEXT NOT NULL, request_json TEXT NOT NULL, state TEXT NOT NULL,
		 receipt_json TEXT NOT NULL DEFAULT '{}', error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
		 updated_at TEXT NOT NULL, UNIQUE(principal_id,command_id))`,
		`INSERT INTO review_actions_origin SELECT * FROM review_actions`,
		`DROP TABLE review_actions`,
		`DROP TABLE review_proposals`,
		`ALTER TABLE review_proposals_origin RENAME TO review_proposals`,
		`ALTER TABLE review_actions_origin RENAME TO review_actions`,
		`UPDATE sqlite_sequence SET seq=MAX(seq,COALESCE((SELECT MAX(seq) FROM review_origin_sequence_watermark),seq)) WHERE name='review_proposals'`,
		`INSERT INTO sqlite_sequence(name,seq) SELECT 'review_proposals',MAX(seq) FROM review_origin_sequence_watermark
		 HAVING MAX(seq) IS NOT NULL AND NOT EXISTS(SELECT 1 FROM sqlite_sequence WHERE name='review_proposals')`,
		`DROP TABLE review_origin_sequence_watermark`,
		`CREATE INDEX review_proposals_run ON review_proposals(principal_id,run_id,sequence)`,
		`CREATE INDEX review_actions_queue ON review_actions(state,created_at)`,
		`CREATE TABLE review_run_capture_commands (
		 principal_id TEXT NOT NULL, command_id TEXT NOT NULL, request_digest TEXT NOT NULL,
		 proposal_id TEXT NOT NULL REFERENCES review_proposals(proposal_id), receipt_json TEXT NOT NULL,
		 created_at TEXT NOT NULL, PRIMARY KEY(principal_id,command_id))`,
		`PRAGMA foreign_key_check`,
	}}
}
