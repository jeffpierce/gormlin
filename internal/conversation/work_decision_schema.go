package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const WorkAdmissionDecisionMigrationVersion = 24

func WorkAdmissionDecisionMigration() ledger.Migration {
	return ledger.Migration{Version: 24, Name: "conversation-work-admission-decisions", SQL: []string{
		`CREATE TABLE work_dispatch_decisions (
			decision_id TEXT PRIMARY KEY,
			receipt_id TEXT NOT NULL UNIQUE,
			work_origin_id TEXT NOT NULL REFERENCES work_origins(work_origin_id),
			command_id TEXT NOT NULL UNIQUE,
			request_digest TEXT NOT NULL,
			request_json TEXT NOT NULL,
			observation_json TEXT NOT NULL,
			outcome TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX work_dispatch_decisions_origin_idx ON work_dispatch_decisions(work_origin_id,command_id)`,
	}}
}
