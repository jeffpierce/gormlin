package discord

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

const MigrationVersion = conversation.DiscordAdminConfigMigrationVersion

func Migration() ledger.Migration { return conversation.DiscordAdminConfigMigration() }

func RetryMigration() ledger.Migration { return conversation.DiscordDeliveryRetryMigration() }
