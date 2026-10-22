package jobs

import "github.com/jeffpierce/gormlin/internal/ledger"

// MigrationVersion is the first command-job schema. Output tables belong to a
// later migration and deliberately do not appear here.
const MigrationVersion = 14

func init() {
	ledger.Register(ledger.Migration{Version: MigrationVersion, Name: "command-job-lifecycle", SQL: []string{
		`CREATE TABLE command_jobs (
			job_id TEXT PRIMARY KEY,
			job_attempt_id TEXT NOT NULL,
			principal_id TEXT NOT NULL,
			host_id TEXT NOT NULL,
			replay_key TEXT NOT NULL UNIQUE,
			request_digest TEXT NOT NULL,
			producer_json TEXT NOT NULL,
			record_json TEXT NOT NULL,
			state TEXT NOT NULL,
			outcome TEXT NOT NULL DEFAULT '',
			terminal_evidence_json TEXT NOT NULL DEFAULT '',
			control_revision INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(job_id, job_attempt_id)
		)`,
		`CREATE INDEX command_jobs_scope_order ON command_jobs(principal_id, host_id, created_at DESC, job_id DESC)`,
		`CREATE INDEX command_jobs_state ON command_jobs(state)`,
		`CREATE TABLE command_job_actions (
			receipt_id TEXT PRIMARY KEY,
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			principal_id TEXT NOT NULL,
			command_id TEXT NOT NULL,
			action_key TEXT NOT NULL UNIQUE,
			admission_json TEXT NOT NULL,
			state_json TEXT NOT NULL,
			state TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(job_id, job_attempt_id) REFERENCES command_jobs(job_id, job_attempt_id),
			UNIQUE(principal_id, command_id)
		)`,
		`CREATE INDEX command_job_actions_target ON command_job_actions(job_id, job_attempt_id, created_at, receipt_id)`,
	}})
	ledger.Register(ledger.Migration{Version: 34, Name: "command-job-foreground-detach", SQL: []string{
		`CREATE TABLE command_job_waiters (
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			waiter_id TEXT NOT NULL UNIQUE,
			principal_id TEXT NOT NULL,
			operation_id TEXT NOT NULL,
			revision INTEGER NOT NULL,
			state TEXT NOT NULL,
			waiter_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(job_id, job_attempt_id),
			FOREIGN KEY(job_id, job_attempt_id) REFERENCES command_jobs(job_id, job_attempt_id)
		)`,
		`CREATE INDEX command_job_waiters_scope ON command_job_waiters(principal_id, operation_id, state, created_at, waiter_id)`,
		`CREATE TABLE command_job_result_outbox (
			result_id TEXT PRIMARY KEY,
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			waiter_id TEXT NOT NULL UNIQUE,
			revision INTEGER NOT NULL,
			result_json TEXT NOT NULL,
			state TEXT NOT NULL,
			reason_code TEXT NOT NULL DEFAULT '',
			publication_json TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(job_id, job_attempt_id) REFERENCES command_jobs(job_id, job_attempt_id),
			UNIQUE(job_id, job_attempt_id)
		)`,
		`CREATE INDEX command_job_result_outbox_state ON command_job_result_outbox(state, created_at, result_id)`,
	}})
}
