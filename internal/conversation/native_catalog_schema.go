package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const NativeCatalogRefreshMigrationVersion = 29

func init() {
	ledger.Register(ledger.Migration{
		Version: NativeCatalogRefreshMigrationVersion,
		Name:    "conversation-native-catalog-refresh",
		SQL: []string{
			`CREATE TABLE native_catalog_refreshes (
				command_id TEXT PRIMARY KEY,
				receipt_id TEXT NOT NULL UNIQUE,
				conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
				attachment_id TEXT NOT NULL,
				attachment_revision INTEGER NOT NULL,
				endpoint_id TEXT NOT NULL,
				endpoint_generation INTEGER NOT NULL,
				expected_head_id TEXT NOT NULL,
				expected_generation INTEGER NOT NULL,
				snapshot_json TEXT NOT NULL,
				fingerprint TEXT NOT NULL,
				source_receipt_id TEXT NOT NULL,
				source_session_id TEXT NOT NULL,
				state TEXT NOT NULL CHECK(state IN ('pending','consumed','superseded','cancelled')),
				operation_id TEXT,
				created_at TEXT NOT NULL,
				terminal_at TEXT
			)`,
			`CREATE UNIQUE INDEX native_catalog_refresh_pending
				ON native_catalog_refreshes(conversation_id) WHERE state='pending'`,
			`CREATE INDEX native_catalog_refresh_history
				ON native_catalog_refreshes(conversation_id,created_at)`,
		},
	})
}
