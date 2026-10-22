package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const WorkExecutionMigrationVersion = 26

func WorkExecutionMigration() ledger.Migration {
	return ledger.Migration{Version: WorkExecutionMigrationVersion, Name: "conversation-work-execution", SQL: []string{
		`CREATE TABLE work_execution_enrollments (
			work_origin_id TEXT PRIMARY KEY REFERENCES work_origins(work_origin_id),
			sequence INTEGER NOT NULL UNIQUE,
			producer_key TEXT NOT NULL,
			producer_json TEXT NOT NULL,
			origin_kind TEXT NOT NULL,
			target_json TEXT NOT NULL,
			command_json TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX work_execution_enrollments_producer_idx ON work_execution_enrollments(producer_key,sequence)`,
		`CREATE TABLE work_execution_plans (
			command_id TEXT PRIMARY KEY,
			work_origin_id TEXT NOT NULL REFERENCES work_execution_enrollments(work_origin_id),
			sequence INTEGER NOT NULL,
			previous_command_id TEXT NULL REFERENCES work_execution_plans(command_id),
			command_json TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(work_origin_id,sequence)
		)`,
		`CREATE INDEX work_execution_plans_origin_idx ON work_execution_plans(work_origin_id,sequence)`,
	}}
}
