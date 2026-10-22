package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

// MigrationVersion follows the retained command-job output schema. Composition
// must import the earlier domain migrations before opening a v16 ledger.
const MigrationVersion = 16

func init() {
	ledger.Register(ledger.Migration{Version: MigrationVersion, Name: "credential-reference-authority", SQL: []string{
		`CREATE TABLE credential_sources (
			source_id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			ownership TEXT NOT NULL,
			locator_json TEXT NOT NULL,
			revision INTEGER NOT NULL CHECK(revision > 0),
			enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX credential_sources_account ON credential_sources(account_id,enabled)`,
		`CREATE TABLE credential_references (
			credential_reference_id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			source_id TEXT NOT NULL REFERENCES credential_sources(source_id),
			enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
			revision INTEGER NOT NULL CHECK(revision > 0),
			current_generation INTEGER,
			resolver_revision INTEGER NOT NULL CHECK(resolver_revision > 0),
			state TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX credential_references_account ON credential_references(account_id,enabled)`,
		`CREATE TABLE credential_reference_grants (
			credential_reference_id TEXT NOT NULL REFERENCES credential_references(credential_reference_id),
			route_instance_id TEXT NOT NULL,
			route_type_id TEXT NOT NULL,
			execution_mode TEXT NOT NULL,
			expected_credential_class TEXT NOT NULL,
			grant_revision INTEGER NOT NULL CHECK(grant_revision > 0),
			PRIMARY KEY(credential_reference_id,route_instance_id,execution_mode)
		)`,
		`CREATE TABLE credential_generations (
			credential_reference_id TEXT NOT NULL REFERENCES credential_references(credential_reference_id),
			generation INTEGER NOT NULL CHECK(generation > 0),
			source_id TEXT NOT NULL REFERENCES credential_sources(source_id),
			source_revision INTEGER NOT NULL CHECK(source_revision > 0),
			reference_revision INTEGER NOT NULL CHECK(reference_revision > 0),
			config_revision TEXT NOT NULL,
			fingerprint_key_id TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			resolver_revision INTEGER NOT NULL CHECK(resolver_revision > 0),
			effective_auth_class TEXT NOT NULL,
			outcome TEXT NOT NULL,
			resolved_at TEXT NOT NULL,
			expires_at TEXT,
			evidence_json TEXT NOT NULL,
			PRIMARY KEY(credential_reference_id,generation)
		)`,
		`CREATE TABLE credential_reference_actions (
			command_id TEXT PRIMARY KEY,
			request_digest TEXT NOT NULL,
			action TEXT NOT NULL,
			config_revision TEXT NOT NULL,
			expected_revision INTEGER NOT NULL,
			receipt_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE credential_resolution_receipts (
			receipt_id TEXT PRIMARY KEY,
			credential_reference_id TEXT NOT NULL,
			config_revision TEXT NOT NULL,
			generation INTEGER,
			outcome TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX credential_resolution_target ON credential_resolution_receipts(credential_reference_id,created_at,receipt_id)`,
	}})
}
