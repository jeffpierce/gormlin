package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const JobResultPublicationMigrationVersion = 35

// JobResultPublicationMigration owns the unique ResultID-to-wake publication
// link. Job terminal evidence and this link are written by their owners; the
// wake and link share the conversation writer transaction.
func JobResultPublicationMigration() ledger.Migration {
	return ledger.Migration{
		Version: JobResultPublicationMigrationVersion,
		Name:    "conversation-job-result-publications",
		SQL: []string{
			`CREATE TABLE job_result_publications (
				result_id TEXT PRIMARY KEY,
				command_id TEXT NOT NULL UNIQUE,
				producer_key TEXT NOT NULL,
				request_digest TEXT NOT NULL,
				wake_origin_id TEXT NOT NULL UNIQUE REFERENCES work_origins(work_origin_id),
				publication_json TEXT NOT NULL,
				created_at TEXT NOT NULL
			)`,
			`CREATE INDEX job_result_publications_producer_idx
				ON job_result_publications(producer_key,created_at,result_id)`,
		},
	}
}

func init() { ledger.Register(JobResultPublicationMigration()) }
