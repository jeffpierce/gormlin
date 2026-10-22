package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

// ProtectedMaterialMigrationVersion is the first authority-owned protected
// provider-material store. The row is metadata only; the value is a DPAPI
// protected payload and is never included in a ledger receipt.
const ProtectedMaterialMigrationVersion = 50

func init() {
	ledger.Register(ledger.Migration{Version: ProtectedMaterialMigrationVersion, Name: "credential-protected-api-material", SQL: []string{
		`CREATE TABLE credential_protected_material (
			-- Verify commits protected material before ApplyProviders observes the
			-- source. The paired migration-51 receipt makes this recoverable after
			-- restart; uncertain activation never deletes committed material.
			source_id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			provider_id TEXT NOT NULL,
			route_type_id TEXT NOT NULL,
			protected_blob BLOB NOT NULL,
			revision INTEGER NOT NULL CHECK(revision > 0),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
	}})
}
