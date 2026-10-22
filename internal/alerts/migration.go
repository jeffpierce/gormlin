package alerts

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 46

const DeliveryMigrationVersion = 48

const DiscordDeliveryMigrationVersion = 94

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "alerts-ceilings-authority", SQL: []string{
		`CREATE TABLE alerts_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL CHECK(revision>0))`,
		`INSERT INTO alerts_meta(singleton,revision) VALUES(1,1)`,
		`CREATE TABLE alerts_preferences (event_kind TEXT NOT NULL, channel TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), updated_at TEXT NOT NULL, PRIMARY KEY(event_kind,channel))`,
	}}
}

func DeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DeliveryMigrationVersion, Name: "alerts-toast-delivery-receipts", SQL: []string{
		`CREATE TABLE alerts_delivery_cursor (singleton INTEGER PRIMARY KEY CHECK(singleton=1), initialized INTEGER NOT NULL CHECK(initialized IN(0,1)), updated_at TEXT NOT NULL)`,
		`INSERT INTO alerts_delivery_cursor(singleton,initialized,updated_at) VALUES(1,0,'')`,
		`CREATE TABLE alerts_deliveries (event_id TEXT NOT NULL, channel TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN('skipped_startup','skipped_disabled','pending','delivered','failed')), attempts INTEGER NOT NULL CHECK(attempts>=0), last_error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, delivered_at TEXT NULL, PRIMARY KEY(event_id,channel))`,
		`CREATE INDEX alerts_deliveries_state ON alerts_deliveries(channel,state)`,
	}}
}

// DiscordDeliveryMigration stores only Discord notification destination and
// attempt provenance. Event identity and channel state stay in alerts_deliveries.
func DiscordDeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DiscordDeliveryMigrationVersion, Name: "alerts-discord-delivery-receipts", SQL: []string{
		`CREATE TABLE alerts_discord_delivery_pins (event_id TEXT PRIMARY KEY, integration_id TEXT NOT NULL, bot_id TEXT NOT NULL DEFAULT '', operator_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL, binding_revision INTEGER NOT NULL, config_revision INTEGER NOT NULL, state TEXT NOT NULL CHECK(state IN('pending','sending','delivered','failed','uncertain','skipped_startup','skipped_disabled')), remote_message_id TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '', next_attempt_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`,
		`CREATE TABLE alerts_discord_delivery_attempts (event_id TEXT NOT NULL, attempt_id TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN('sending','delivered','failed','uncertain','pending')), config_revision INTEGER NOT NULL, credential_generation INTEGER NOT NULL, remote_message_id TEXT NOT NULL DEFAULT '', cause TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, finished_at TEXT NULL, PRIMARY KEY(event_id,attempt_id))`,
		`CREATE INDEX alerts_discord_delivery_state ON alerts_discord_delivery_pins(state,updated_at)`,
	}}
}
