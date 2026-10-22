package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const DiscordAdminConfigMigrationVersion = 90

func DiscordAdminConfigMigration() ledger.Migration {
	return ledger.Migration{Version: DiscordAdminConfigMigrationVersion, Name: "discord-operator-config", SQL: []string{
		`CREATE TABLE discord_admin_config (
		 principal_id TEXT PRIMARY KEY, integration_id TEXT NOT NULL UNIQUE,
		 config_revision INTEGER NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
		 operator_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL, bot_id TEXT NOT NULL DEFAULT '',
		 credential_reference_id TEXT NOT NULL DEFAULT '', credential_generation INTEGER NOT NULL DEFAULT 0,
		 binding_revision INTEGER NOT NULL DEFAULT 0, connection_state TEXT NOT NULL,
		 observed_at TEXT, cause TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE discord_admin_commands (
		 principal_id TEXT NOT NULL, command_id TEXT NOT NULL, request_digest TEXT NOT NULL,
		 receipt_json TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(principal_id,command_id))`,
		`CREATE INDEX discord_config_enabled ON discord_admin_config(enabled,connection_state)`,
	}}
}

func DiscordDeliveryRetryMigration() ledger.Migration {
	return ledger.Migration{Version: 91, Name: "discord-delivery-retry-time", SQL: []string{
		`ALTER TABLE discord_frame_deliveries ADD COLUMN next_attempt_at TEXT`,
	}}
}

func DiscordThreadRoutingMigration() ledger.Migration {
	return ledger.Migration{Version: 93, Name: "discord-mapped-thread-routing", SQL: []string{
		`CREATE TABLE discord_route_threads (
		 integration_id TEXT NOT NULL, bot_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL, remote_thread_id TEXT NOT NULL,
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id), attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
		 created_at TEXT NOT NULL, PRIMARY KEY(integration_id,bot_id,dm_channel_id,remote_thread_id))`,
	}}
}

func DiscordMessagingMigration() ledger.Migration {
	return ledger.Migration{Version: 89, Name: "discord-shared-inbox-and-delivery", SQL: []string{
		`ALTER TABLE conversation_inbox ADD COLUMN transport TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE discord_source_events (
		 integration_id TEXT NOT NULL, event_id TEXT NOT NULL, principal_id TEXT NOT NULL,
		 bot_id TEXT NOT NULL, operator_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL,
		 binding_revision INTEGER NOT NULL, config_revision INTEGER NOT NULL,
		 payload_digest TEXT NOT NULL, route_digest TEXT NOT NULL,
		 item_id TEXT NOT NULL REFERENCES conversation_inbox(item_id),
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 created_at TEXT NOT NULL, PRIMARY KEY(integration_id,event_id)
		)`,
		`CREATE INDEX discord_source_conversation ON discord_source_events(conversation_id,created_at)`,
		`CREATE TABLE discord_delivery_cursors (
	 endpoint_id TEXT NOT NULL, integration_id TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
	 attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
	 bot_id TEXT NOT NULL, operator_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL,
	 binding_revision INTEGER NOT NULL, config_revision INTEGER NOT NULL,
	 start_sequence INTEGER NOT NULL, through_sequence INTEGER NOT NULL DEFAULT 0,
	 active INTEGER NOT NULL CHECK(active IN (0,1)), updated_at TEXT NOT NULL,
	 PRIMARY KEY(endpoint_id,integration_id,conversation_id,binding_revision)
	)`,
		`CREATE INDEX discord_cursor_active ON discord_delivery_cursors(endpoint_id,integration_id,active,conversation_id)`,
		`CREATE TABLE discord_stream_projections (
		 endpoint_id TEXT NOT NULL, integration_id TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 operation_id TEXT NOT NULL, binding_revision INTEGER NOT NULL, through_sequence INTEGER NOT NULL,
		 projection_revision INTEGER NOT NULL, content TEXT NOT NULL, remote_message_ids_json TEXT NOT NULL,
		 finished INTEGER NOT NULL CHECK(finished IN (0,1)), updated_at TEXT NOT NULL,
		 PRIMARY KEY(endpoint_id,integration_id,conversation_id,operation_id,binding_revision))`,
		`CREATE TABLE discord_frame_deliveries (
	 delivery_id TEXT PRIMARY KEY, endpoint_id TEXT NOT NULL, integration_id TEXT NOT NULL,
	 attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
	 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
	 frame_id TEXT NOT NULL REFERENCES conversation_frames(frame_id), conversation_sequence INTEGER NOT NULL,
	 operation_id TEXT NOT NULL, bot_id TEXT NOT NULL, operator_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL,
	 binding_revision INTEGER NOT NULL, config_revision INTEGER NOT NULL,
	 projection_revision INTEGER NOT NULL, through_sequence INTEGER NOT NULL,
	 chunks_json TEXT NOT NULL, remote_message_ids_json TEXT NOT NULL,
	 status TEXT NOT NULL, attempt_id TEXT NOT NULL DEFAULT '', attempted_at TEXT,
	 cause TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		 UNIQUE(endpoint_id,integration_id,conversation_id,frame_id,projection_revision,binding_revision)
	)`,
		`CREATE INDEX discord_delivery_pending ON discord_frame_deliveries(status,updated_at,delivery_id)`,
		`CREATE TABLE discord_delivery_attempts (
		 attempt_id TEXT PRIMARY KEY, delivery_id TEXT NOT NULL REFERENCES discord_frame_deliveries(delivery_id),
		 observed_config_revision INTEGER NOT NULL, credential_generation INTEGER NOT NULL,
	 status TEXT NOT NULL, remote_message_ids_json TEXT NOT NULL, cause TEXT NOT NULL DEFAULT '',
	 started_at TEXT NOT NULL, finished_at TEXT)`,
		`CREATE INDEX discord_attempt_delivery ON discord_delivery_attempts(delivery_id,started_at,attempt_id)`,
		`CREATE TABLE discord_delivery_reroutes (
	 principal_id TEXT NOT NULL, command_id TEXT NOT NULL, request_digest TEXT NOT NULL,
	 delivery_id TEXT NOT NULL REFERENCES discord_frame_deliveries(delivery_id), receipt_json TEXT NOT NULL,
	 created_at TEXT NOT NULL, PRIMARY KEY(principal_id,command_id))`,
		`CREATE TABLE discord_route_messages (
	 integration_id TEXT NOT NULL, bot_id TEXT NOT NULL, dm_channel_id TEXT NOT NULL,
	 remote_message_id TEXT NOT NULL, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
	 attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
	 created_at TEXT NOT NULL, PRIMARY KEY(integration_id,bot_id,dm_channel_id,remote_message_id)
	)`,
	}}
}
