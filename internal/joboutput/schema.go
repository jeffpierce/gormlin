package joboutput

import "github.com/jeffpierce/gormlin/internal/ledger"

// MigrationVersion follows the command-job lifecycle migration. Output rows
// refer to the lifecycle target but never mutate its authority.
const MigrationVersion = 15

func init() {
	ledger.Register(ledger.Migration{Version: MigrationVersion, Name: "command-job-output-capture", SQL: []string{
		`CREATE TABLE command_job_output_captures (
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			owner_json TEXT NOT NULL,
			durable_through INTEGER NOT NULL DEFAULT 0,
			retained_bytes INTEGER NOT NULL DEFAULT 0,
			dropped_bytes INTEGER NOT NULL DEFAULT 0,
			reserved_bytes INTEGER NOT NULL DEFAULT 0,
			reserved_chunks INTEGER NOT NULL DEFAULT 0,
			closed INTEGER NOT NULL DEFAULT 0,
			drain_complete INTEGER NOT NULL DEFAULT 0,
			unknown_tail INTEGER NOT NULL DEFAULT 0,
			loss_reasons_json TEXT NOT NULL DEFAULT '[]',
			updated_at TEXT NOT NULL,
			PRIMARY KEY(job_id, job_attempt_id),
			FOREIGN KEY(job_id, job_attempt_id) REFERENCES command_jobs(job_id, job_attempt_id)
		)`,
		`CREATE TABLE command_job_output_publications (
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			publication_no INTEGER NOT NULL,
			start_offset INTEGER NOT NULL,
			end_offset INTEGER NOT NULL,
			source TEXT NOT NULL,
			state TEXT NOT NULL,
			object_digest TEXT NOT NULL DEFAULT '',
			object_media_type TEXT NOT NULL DEFAULT '',
			object_size INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			PRIMARY KEY(job_id, job_attempt_id, publication_no),
			FOREIGN KEY(job_id, job_attempt_id) REFERENCES command_job_output_captures(job_id, job_attempt_id)
		)`,
		`CREATE TABLE command_job_output_segments (
			job_id TEXT NOT NULL,
			job_attempt_id TEXT NOT NULL,
			start_offset INTEGER NOT NULL,
			end_offset INTEGER NOT NULL,
			source TEXT NOT NULL,
			object_digest TEXT NOT NULL,
			object_media_type TEXT NOT NULL,
			object_size INTEGER NOT NULL,
			publication_no INTEGER NOT NULL,
			PRIMARY KEY(job_id, job_attempt_id, start_offset),
			FOREIGN KEY(job_id, job_attempt_id, publication_no) REFERENCES command_job_output_publications(job_id, job_attempt_id, publication_no)
		)`,
		`CREATE INDEX command_job_output_segments_order ON command_job_output_segments(job_id, job_attempt_id, start_offset)`,
	}})
}
