package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 9, Name: "conversation-dispatch-and-delivery", SQL: []string{
		`CREATE TABLE dispatch_intents (
		 operation_id TEXT PRIMARY KEY, command_id TEXT NOT NULL UNIQUE,
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 expected_head_id TEXT NOT NULL, expected_generation INTEGER NOT NULL,
		 command_json TEXT NOT NULL, accepted_json TEXT NOT NULL, origin_json TEXT NOT NULL,
		 state TEXT NOT NULL, active INTEGER NOT NULL CHECK(active IN (0,1)),
		 accepted_at TEXT NOT NULL, effect_started_at TEXT, terminal_at TEXT, terminal_reason TEXT
		)`,
		`CREATE UNIQUE INDEX dispatch_intents_active_conversation ON dispatch_intents(conversation_id) WHERE active=1`,
		`CREATE TABLE conversation_frames (
		 frame_id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 conversation_sequence INTEGER NOT NULL, operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 event_key TEXT NOT NULL, schema_version TEXT NOT NULL, payload_json TEXT NOT NULL, created_at TEXT NOT NULL,
		 UNIQUE(conversation_id,conversation_sequence), UNIQUE(operation_id,event_key)
		)`,
		`CREATE INDEX conversation_frames_operation ON conversation_frames(operation_id,conversation_sequence)`,
		`CREATE TABLE frame_deliveries (
		 attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
		 frame_id TEXT NOT NULL REFERENCES conversation_frames(frame_id),
		 acknowledged INTEGER NOT NULL DEFAULT 0, acknowledged_at TEXT,
		 PRIMARY KEY(attachment_id,frame_id)
		)`,
	}})
}
