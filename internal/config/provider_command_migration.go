package config

import "github.com/jeffpierce/gormlin/internal/ledger"

// ProviderCommandMigrationVersion is the migration slot provider command
// receipts used. Provider command receipts are deleted; the function stays only
// so callers that still register it compile, and it creates nothing.
const ProviderCommandMigrationVersion = 18

func ProviderCommandMigration() ledger.Migration {
	return ledger.Migration{Version: ProviderCommandMigrationVersion, Name: "provider-command-receipts-retired"}
}
