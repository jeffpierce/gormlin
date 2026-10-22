package teams

import "github.com/jeffpierce/gormlin/internal/ledger"

// ActivityMigration adds the durable feed used for independent history and
// unread projections. Existing message read cursors are retained and expanded
// into exact per-activity acknowledgments during the same upgrade.
const ActivityMigrationVersion = 60

func ActivityMigration() ledger.Migration {
	return ledger.Migration{Version: ActivityMigrationVersion, Name: "teams-retained-activity", SQL: []string{
		`CREATE TABLE teams_activity (
			activity_sequence INTEGER PRIMARY KEY AUTOINCREMENT,
			activity_id TEXT NOT NULL UNIQUE,
			activity_key TEXT NOT NULL UNIQUE,
			message_id TEXT NOT NULL REFERENCES teams_messages(message_id),
			delivery_id TEXT NULL REFERENCES teams_deliveries(delivery_id),
			channel_kind TEXT NOT NULL CHECK(channel_kind IN ('broadcast','agent')),
			target_agent_id TEXT NOT NULL DEFAULT '',
			activity_kind TEXT NOT NULL CHECK(activity_kind IN ('admitted','completed','failed','uncertain')),
			delivery_target_agent_id TEXT NULL,
			operation_id TEXT NULL,
			receipt_id TEXT NULL,
			state TEXT NOT NULL CHECK(state IN ('pending','accepted','completed','failed','uncertain')),
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX teams_activity_destination ON teams_activity(channel_kind,target_agent_id,activity_sequence)`,
		`CREATE TABLE teams_activity_acks (
			principal_id TEXT NOT NULL,
			activity_sequence INTEGER NOT NULL REFERENCES teams_activity(activity_sequence),
			acknowledged_at TEXT NOT NULL,
			PRIMARY KEY(principal_id,activity_sequence)
		)`,
		`ALTER TABLE teams_reads ADD COLUMN activity_sequence INTEGER NOT NULL DEFAULT 0`,
		`INSERT OR IGNORE INTO teams_activity(activity_id,activity_key,message_id,delivery_id,channel_kind,target_agent_id,activity_kind,delivery_target_agent_id,operation_id,receipt_id,state,created_at)
			SELECT activity_id,activity_key,message_id,delivery_id,channel_kind,target_agent_id,activity_kind,delivery_target_agent_id,operation_id,receipt_id,state,created_at FROM (
				SELECT 'teams-activity-message-'||m.message_id AS activity_id, 'message:'||m.message_id AS activity_key, m.message_id, NULL AS delivery_id, m.channel_kind, COALESCE(m.target_agent_id,'') AS target_agent_id, 'admitted' AS activity_kind, NULL AS delivery_target_agent_id, NULL AS operation_id, NULL AS receipt_id, m.state, m.created_at, 0 AS order_rank, m.sequence AS row_sequence FROM teams_messages m
				UNION ALL
				SELECT 'teams-activity-delivery-'||d.delivery_id||'-'||d.state||'-'||COALESCE(d.operation_id,'')||'-'||COALESCE(d.receipt_id,''), 'delivery:'||d.delivery_id||':'||d.state||':'||COALESCE(d.operation_id,'')||':'||COALESCE(d.receipt_id,''), d.message_id, d.delivery_id, m.channel_kind, COALESCE(m.target_agent_id,''), d.state, d.target_agent_id, d.operation_id, d.receipt_id, d.state, COALESCE(d.settled_at,d.created_at), 1, m.sequence FROM teams_deliveries d JOIN teams_messages m ON m.message_id=d.message_id WHERE d.state IN ('completed','failed','uncertain')
			) ORDER BY created_at,order_rank,row_sequence`,
		`INSERT OR IGNORE INTO teams_activity_acks(principal_id,activity_sequence,acknowledged_at)
			SELECT r.principal_id,a.activity_sequence,r.updated_at FROM teams_reads r JOIN teams_activity a ON a.channel_kind=r.channel_kind AND a.target_agent_id=r.target_agent_id JOIN teams_messages m ON m.message_id=a.message_id WHERE m.sequence<=r.last_sequence AND a.created_at<=r.updated_at`,
	}}
}
