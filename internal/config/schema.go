package config

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 10, Name: "durable-configuration-authority", SQL: []string{
		`CREATE TABLE configuration_revisions (revision INTEGER PRIMARY KEY CHECK(revision>0), snapshot_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE configuration_active (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL REFERENCES configuration_revisions(revision), bootstrap_file_digest TEXT NOT NULL)`,
		`CREATE TABLE configuration_actions (command_id TEXT PRIMARY KEY, request_digest TEXT NOT NULL,
		 source TEXT NOT NULL, endpoint_json TEXT NOT NULL, expected_revision TEXT NOT NULL, observed_revision INTEGER NOT NULL,
		 resulting_revision INTEGER REFERENCES configuration_revisions(revision), outcome TEXT NOT NULL,
		 receipt_id TEXT NOT NULL UNIQUE, receipt_json TEXT NOT NULL, consumer_result_json TEXT, created_at TEXT NOT NULL)`,
		`CREATE TABLE configuration_consumers (event_id TEXT PRIMARY KEY, command_id TEXT REFERENCES configuration_actions(command_id),
		 revision INTEGER NOT NULL REFERENCES configuration_revisions(revision), consumer_id TEXT NOT NULL,
		 outcome TEXT NOT NULL, error_code TEXT NOT NULL, created_at TEXT NOT NULL)`,
	}})
}
