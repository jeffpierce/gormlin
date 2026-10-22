package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

// APIKeyReceiptMigrationVersion reserves the durable, secret-free Verify and
// Activate receipts. Protected material remains in migration 50.
const APIKeyReceiptMigrationVersion = 51

func init() {
	ledger.Register(ledger.Migration{Version: APIKeyReceiptMigrationVersion, Name: "credential-api-key-receipts", SQL: []string{
		`CREATE TABLE credential_api_key_receipts (
			command_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL,
			status TEXT NOT NULL,
			request_digest TEXT NOT NULL DEFAULT '',
			secret_digest TEXT NOT NULL DEFAULT '',
			receipt_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX credential_api_key_receipts_principal ON credential_api_key_receipts(principal_id,created_at)`,
	}})
}
