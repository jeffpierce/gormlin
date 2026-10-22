package review

import "github.com/jeffpierce/gormlin/internal/ledger"

func ActionsMigration() ledger.Migration {
	return ledger.Migration{Version: 45, Name: "review-actions-and-landing-tasks", SQL: []string{
		`ALTER TABLE review_proposals ADD COLUMN projection_json TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE review_actions (
		 task_id TEXT PRIMARY KEY, command_id TEXT NOT NULL, principal_id TEXT NOT NULL,
		 proposal_id TEXT NOT NULL REFERENCES review_proposals(proposal_id), request_digest TEXT NOT NULL,
		 action TEXT NOT NULL, request_json TEXT NOT NULL, state TEXT NOT NULL,
		 receipt_json TEXT NOT NULL DEFAULT '{}', error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
		 updated_at TEXT NOT NULL, UNIQUE(principal_id,command_id))`,
		`CREATE INDEX review_actions_queue ON review_actions(state,created_at)`,
	}}
}
