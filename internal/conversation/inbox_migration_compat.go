package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Transitional wave B compatibility. The tables these migrations created are
// gone: inbox, wake, live-control and Discord delivery state is in process or
// a transcript line. Wave C deletes these names with their remaining callers.

const DiscordAdminConfigMigrationVersion = 90

func WakeStopMigration() ledger.Migration {
	return ledger.Migration{Version: 57, Name: "conversation-wake-stop"}
}

func DiscordAdminConfigMigration() ledger.Migration {
	return ledger.Migration{Version: DiscordAdminConfigMigrationVersion, Name: "discord-operator-config"}
}

func DiscordDeliveryRetryMigration() ledger.Migration {
	return ledger.Migration{Version: 91, Name: "discord-delivery-retry-time"}
}

func DiscordThreadRoutingMigration() ledger.Migration {
	return ledger.Migration{Version: 93, Name: "discord-mapped-thread-routing"}
}

func DiscordMessagingMigration() ledger.Migration {
	return ledger.Migration{Version: 89, Name: "discord-shared-inbox-and-delivery"}
}
