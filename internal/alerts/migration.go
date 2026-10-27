package alerts

import "github.com/jeffpierce/gormlin/internal/ledger"

// The ledger is deleted; these keep their names so callers compile until
// wave C removes them. They carry no SQL.
const MigrationVersion = 46

const DeliveryMigrationVersion = 48

const DiscordDeliveryMigrationVersion = 94

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "alerts-ceilings-authority"}
}

func DeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DeliveryMigrationVersion, Name: "alerts-toast-delivery-receipts"}
}

func DiscordDeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DiscordDeliveryMigrationVersion, Name: "alerts-discord-delivery-receipts"}
}
