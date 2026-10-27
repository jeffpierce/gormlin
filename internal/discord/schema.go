package discord

import "github.com/jeffpierce/gormlin/internal/ledger"

// Retired ledger migrations. Discord settings are the settings.json "discord"
// section and delivery positions are rebuilt in memory; these carry no SQL and
// stay only so the composition root compiles until wave C deletes them.
const MigrationVersion = 90

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "discord-retired"}
}

func RetryMigration() ledger.Migration {
	return ledger.Migration{Version: 91, Name: "discord-delivery-retry-retired"}
}
