package teams

import "github.com/jeffpierce/gormlin/internal/ledger"

// ChannelsMigration adds named destinations and rebuilds destination-keyed
// tables as a single normal migration transaction. Registration belongs to
// the host composition owner because migration versions are global.
func ChannelsMigration() ledger.Migration {
	return ledger.Migration{
		Version: 102,
		Name:    "teams-named-channel-destinations",
		SQL: []string{
			`CREATE TABLE teams_channel_catalog (
				principal_id TEXT PRIMARY KEY,
				revision INTEGER NOT NULL DEFAULT 0,
				next_sequence INTEGER NOT NULL DEFAULT 1
			)`,
			`CREATE TABLE teams_channels (
				channel_id TEXT PRIMARY KEY,
				principal_id TEXT NOT NULL,
				sequence INTEGER NOT NULL,
				name TEXT NOT NULL,
				name_key TEXT NOT NULL,
				state TEXT NOT NULL CHECK(state IN ('active','archived')),
				revision INTEGER NOT NULL CHECK(revision>0),
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL,
				UNIQUE(principal_id,sequence),
				UNIQUE(principal_id,channel_id)
			)`,
			`CREATE UNIQUE INDEX teams_channels_active_name
				ON teams_channels(principal_id,name_key) WHERE state='active'`,
			`CREATE TABLE teams_channel_members (
				principal_id TEXT NOT NULL,
				channel_id TEXT NOT NULL,
				standing_agent_id TEXT NOT NULL,
				added_at TEXT NOT NULL,
				PRIMARY KEY(principal_id,channel_id,standing_agent_id),
				FOREIGN KEY(principal_id,channel_id)
					REFERENCES teams_channels(principal_id,channel_id)
			)`,
			`CREATE TABLE teams_channel_commands (
				principal_id TEXT NOT NULL,
				command_id TEXT NOT NULL,
				request_json TEXT NOT NULL,
				result_json TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY(principal_id,command_id)
			)`,
			`CREATE TABLE teams_migration_102_sequences (name TEXT PRIMARY KEY, seq INTEGER NOT NULL)`,
			`INSERT INTO teams_migration_102_sequences(name,seq)
				SELECT name,seq FROM sqlite_sequence
				WHERE name IN ('teams_messages','teams_activity')`,
			`CREATE TABLE teams_messages_v102 (
				sequence INTEGER PRIMARY KEY AUTOINCREMENT,
				message_id TEXT NOT NULL UNIQUE,
				command_id TEXT NOT NULL UNIQUE,
				sender_id TEXT NOT NULL,
				channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent','team')),
				target_agent_id TEXT NULL,
				channel_id TEXT NULL,
				channel_revision INTEGER NOT NULL DEFAULT 0,
				body TEXT NOT NULL,
				state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
				created_at TEXT NOT NULL,
				CHECK(
					(channel_kind='broadcast' AND target_agent_id IS NULL AND channel_id IS NULL) OR
					(channel_kind='agent' AND target_agent_id IS NOT NULL AND target_agent_id<>'' AND channel_id IS NULL) OR
					(channel_kind='team' AND target_agent_id IS NULL AND channel_id IS NOT NULL AND channel_id<>'')
				),
				FOREIGN KEY(sender_id,channel_id)
					REFERENCES teams_channels(principal_id,channel_id)
			)`,
			`INSERT INTO teams_messages_v102(
				sequence,message_id,command_id,sender_id,channel_kind,target_agent_id,
				body,state,created_at
			)
			SELECT sequence,message_id,command_id,sender_id,channel_kind,target_agent_id,
				body,state,created_at FROM teams_messages`,
			`CREATE TABLE teams_deliveries_v102 (
				delivery_id TEXT PRIMARY KEY,
				message_id TEXT NOT NULL REFERENCES teams_messages_v102(message_id),
				target_agent_id TEXT NOT NULL,
				conversation_id TEXT NULL,
				target_json TEXT NULL,
				operation_id TEXT NULL,
				receipt_id TEXT NULL,
				state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
				error TEXT NULL,
				created_at TEXT NOT NULL,
				settled_at TEXT NULL,
				work_origin_id TEXT NULL REFERENCES work_origins(work_origin_id),
				enrollment_sequence INTEGER NULL,
				producer_revision INTEGER NULL,
				UNIQUE(message_id,target_agent_id)
			)`,
			`INSERT INTO teams_deliveries_v102(
				delivery_id,message_id,target_agent_id,conversation_id,target_json,
				operation_id,receipt_id,state,error,created_at,settled_at,
				work_origin_id,enrollment_sequence,producer_revision
			)
			SELECT delivery_id,message_id,target_agent_id,conversation_id,target_json,
				operation_id,receipt_id,state,error,created_at,settled_at,
				work_origin_id,enrollment_sequence,producer_revision FROM teams_deliveries`,
			`CREATE TABLE teams_activity_v102 (
				activity_sequence INTEGER PRIMARY KEY AUTOINCREMENT,
				activity_id TEXT NOT NULL UNIQUE,
				activity_key TEXT NOT NULL UNIQUE,
				message_id TEXT NOT NULL REFERENCES teams_messages_v102(message_id),
				delivery_id TEXT NULL REFERENCES teams_deliveries_v102(delivery_id),
				channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent','team')),
				target_agent_id TEXT NOT NULL DEFAULT '',
				channel_id TEXT NOT NULL DEFAULT '',
				activity_kind TEXT NOT NULL CHECK(activity_kind IN ('admitted','completed','failed','uncertain')),
				delivery_target_agent_id TEXT NULL,
				operation_id TEXT NULL,
				receipt_id TEXT NULL,
				state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
				created_at TEXT NOT NULL,
				CHECK(
					(channel_kind='broadcast' AND target_agent_id='' AND channel_id='') OR
					(channel_kind='agent' AND target_agent_id<>'' AND channel_id='') OR
					(channel_kind='team' AND target_agent_id='' AND channel_id<>'')
				)
			)`,
			`INSERT INTO teams_activity_v102(
				activity_sequence,activity_id,activity_key,message_id,delivery_id,
				channel_kind,target_agent_id,activity_kind,delivery_target_agent_id,
				operation_id,receipt_id,state,created_at
			)
			SELECT activity_sequence,activity_id,activity_key,message_id,delivery_id,
				channel_kind,target_agent_id,activity_kind,delivery_target_agent_id,
				operation_id,receipt_id,state,created_at FROM teams_activity`,
			`CREATE TABLE teams_activity_acks_v102 (
				principal_id TEXT NOT NULL,
				activity_sequence INTEGER NOT NULL REFERENCES teams_activity_v102(activity_sequence),
				acknowledged_at TEXT NOT NULL,
				PRIMARY KEY(principal_id,activity_sequence)
			)`,
			`INSERT INTO teams_activity_acks_v102
				SELECT principal_id,activity_sequence,acknowledged_at FROM teams_activity_acks`,
			`CREATE TABLE teams_reads_v102 (
				principal_id TEXT NOT NULL,
				channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent','team')),
				target_agent_id TEXT NOT NULL DEFAULT '',
				channel_id TEXT NOT NULL DEFAULT '',
				last_sequence INTEGER NOT NULL CHECK(last_sequence>=0),
				updated_at TEXT NOT NULL,
				activity_sequence INTEGER NOT NULL DEFAULT 0,
				PRIMARY KEY(principal_id,channel_kind,target_agent_id,channel_id),
				CHECK(
					(channel_kind='broadcast' AND target_agent_id='' AND channel_id='') OR
					(channel_kind='agent' AND target_agent_id<>'' AND channel_id='') OR
					(channel_kind='team' AND target_agent_id='' AND channel_id<>'')
				)
			)`,
			`INSERT INTO teams_reads_v102(
				principal_id,channel_kind,target_agent_id,last_sequence,updated_at,activity_sequence
			)
			SELECT principal_id,channel_kind,target_agent_id,last_sequence,updated_at,activity_sequence
				FROM teams_reads`,
			// Drop in dependency order so every old message, delivery, activity,
			// acknowledgement, and read cursor has already been copied.
			`DROP TABLE teams_activity_acks`,
			`DROP TABLE teams_activity`,
			`DROP TABLE teams_deliveries`,
			`DROP TABLE teams_reads`,
			`DROP TABLE teams_messages`,
			`CREATE INDEX teams_deliveries_target ON teams_deliveries_v102(target_agent_id,created_at)`,
			`CREATE UNIQUE INDEX teams_deliveries_work_origin_idx
				ON teams_deliveries_v102(work_origin_id) WHERE work_origin_id IS NOT NULL`,
			`CREATE INDEX teams_activity_destination ON teams_activity_v102(channel_kind,target_agent_id,channel_id,activity_sequence)`,
			`ALTER TABLE teams_messages_v102 RENAME TO teams_messages`,
			`ALTER TABLE teams_deliveries_v102 RENAME TO teams_deliveries`,
			`ALTER TABLE teams_activity_v102 RENAME TO teams_activity`,
			`ALTER TABLE teams_activity_acks_v102 RENAME TO teams_activity_acks`,
			`ALTER TABLE teams_reads_v102 RENAME TO teams_reads`,
			`UPDATE sqlite_sequence SET seq=MAX(seq,COALESCE((
				SELECT seq FROM teams_migration_102_sequences WHERE name='teams_messages'
			),0)) WHERE name='teams_messages'`,
			`UPDATE sqlite_sequence SET seq=MAX(seq,COALESCE((
				SELECT seq FROM teams_migration_102_sequences WHERE name='teams_activity'
			),0)) WHERE name='teams_activity'`,
			`INSERT INTO sqlite_sequence(name,seq)
				SELECT name,seq FROM teams_migration_102_sequences saved
				WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence current WHERE current.name=saved.name)`,
			`DROP TABLE teams_migration_102_sequences`,
		},
	}
}
