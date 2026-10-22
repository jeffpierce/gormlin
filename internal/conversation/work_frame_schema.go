package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// WorkFrameMigrationVersion is the common ownership schema for conversation
// frames. It follows the work-origin rebuild in migration 21.
const WorkFrameMigrationVersion = 22

// WorkFrameMigration returns the explicitly composed common frame-owner
// migration. It is intentionally not registered from this package: consumers
// which do not compose work admission must remain usable on migration 20.
func WorkFrameMigration() ledger.Migration {
	return ledger.Migration{Version: WorkFrameMigrationVersion, Name: "conversation-common-frame-ownership", SQL: []string{
		`CREATE TABLE conversation_frame_operations (
			operation_id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			dispatch_operation_id TEXT NULL UNIQUE REFERENCES dispatch_intents(operation_id),
			work_origin_id TEXT NULL UNIQUE REFERENCES work_origins(work_origin_id),
			CHECK ((dispatch_operation_id IS NOT NULL AND work_origin_id IS NULL) OR
				(dispatch_operation_id IS NULL AND work_origin_id IS NOT NULL))
		)`,
		`CREATE INDEX conversation_frame_operations_conversation_idx ON conversation_frame_operations(conversation_id,operation_id)`,
		`INSERT INTO conversation_frame_operations(operation_id,conversation_id,dispatch_operation_id,work_origin_id)
			SELECT operation_id,conversation_id,operation_id,NULL FROM dispatch_intents`,
		`INSERT INTO conversation_frame_operations(operation_id,conversation_id,dispatch_operation_id,work_origin_id)
			SELECT operation_id,destination_conversation_id,NULL,work_origin_id FROM work_origins`,
		`CREATE TRIGGER dispatch_intents_frame_operation_after_insert
			AFTER INSERT ON dispatch_intents
			BEGIN
				INSERT INTO conversation_frame_operations(operation_id,conversation_id,dispatch_operation_id,work_origin_id)
				VALUES(NEW.operation_id,NEW.conversation_id,NEW.operation_id,NULL);
			END`,
		`CREATE TRIGGER work_origins_frame_operation_after_insert
			AFTER INSERT ON work_origins
			BEGIN
				INSERT INTO conversation_frame_operations(operation_id,conversation_id,dispatch_operation_id,work_origin_id)
				VALUES(NEW.operation_id,NEW.destination_conversation_id,NULL,NEW.work_origin_id);
			END`,
		// The delivery table is the leaf. Build both replacements before
		// dropping either old parent so every payload and acknowledgement can
		// be copied while the original rows still exist.
		`PRAGMA defer_foreign_keys = ON`,
		`CREATE TABLE conversation_frames_new (
			frame_id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			conversation_sequence INTEGER NOT NULL,
			operation_id TEXT NOT NULL REFERENCES conversation_frame_operations(operation_id),
			event_key TEXT NOT NULL,
			schema_version TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(conversation_id,conversation_sequence),
			UNIQUE(operation_id,event_key)
		)`,
		`CREATE TABLE frame_deliveries_new (
			attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
			frame_id TEXT NOT NULL REFERENCES conversation_frames_new(frame_id),
			acknowledged INTEGER NOT NULL DEFAULT 0,
			acknowledged_at TEXT,
			PRIMARY KEY(attachment_id,frame_id)
		)`,
		`INSERT INTO conversation_frames_new(frame_id,conversation_id,conversation_sequence,operation_id,event_key,schema_version,payload_json,created_at)
			SELECT frame_id,conversation_id,conversation_sequence,operation_id,event_key,schema_version,payload_json,created_at FROM conversation_frames`,
		`INSERT INTO frame_deliveries_new(attachment_id,frame_id,acknowledged,acknowledged_at)
			SELECT attachment_id,frame_id,acknowledged,acknowledged_at FROM frame_deliveries`,
		`DROP TABLE frame_deliveries`,
		`DROP TABLE conversation_frames`,
		`ALTER TABLE conversation_frames_new RENAME TO conversation_frames`,
		`ALTER TABLE frame_deliveries_new RENAME TO frame_deliveries`,
		`CREATE INDEX conversation_frames_operation ON conversation_frames(operation_id,conversation_sequence)`,
	}}
}
