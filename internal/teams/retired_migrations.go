package teams

import "github.com/jeffpierce/gormlin/internal/ledger"

// Retired ledger migrations. Teams messages are transcript lines and channels
// are the settings.json "teams" section; these carry no SQL and stay only so
// the composition root and old tests compile until wave C deletes them.
const (
	MigrationVersion         = 41
	DeliveryMigrationVersion = 58
	ActivityMigrationVersion = 60
)

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "teams-retired"}
}

func DeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DeliveryMigrationVersion, Name: "teams-delivery-retired"}
}

func ActivityMigration() ledger.Migration {
	return ledger.Migration{Version: ActivityMigrationVersion, Name: "teams-activity-retired"}
}

func ChannelsMigration() ledger.Migration {
	return ledger.Migration{Version: 102, Name: "teams-channels-retired"}
}
