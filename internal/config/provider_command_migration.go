package config

import "github.com/jeffpierce/gormlin/internal/ledger"

const ProviderCommandMigrationVersion = 18

func ProviderCommandMigration() ledger.Migration {
	return ledger.Migration{
		Version: ProviderCommandMigrationVersion,
		Name:    "provider-command-receipts",
		SQL: []string{
			`CREATE TABLE provider_command_receipts (
				command_id TEXT PRIMARY KEY,
				request_digest TEXT NOT NULL,
				attempt_id TEXT NOT NULL,
				receipt_id TEXT NOT NULL UNIQUE,
				expected_revision INTEGER NOT NULL CHECK(expected_revision > 0),
				resulting_revision INTEGER NOT NULL CHECK(resulting_revision > 0),
				outcome TEXT NOT NULL CHECK(outcome = 'applied'),
				receipt_json TEXT NOT NULL,
				created_at TEXT NOT NULL
			)`,
			`CREATE INDEX provider_command_receipts_revision ON provider_command_receipts(resulting_revision,created_at)`,
		},
	}
}
