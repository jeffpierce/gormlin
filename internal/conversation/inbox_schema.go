package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 71, Name: "single-inbox-arrival", SQL: []string{
		`ALTER TABLE conversation_inbox ADD COLUMN arrival_sequence INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE conversation_inbox ADD COLUMN edited_by TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversation_inbox ADD COLUMN interrupt_operation_id TEXT NOT NULL DEFAULT ''`,
		`WITH arrivals AS (SELECT item_id,ROW_NUMBER() OVER (ORDER BY created_at,rowid) sequence FROM conversation_inbox)
 UPDATE conversation_inbox SET arrival_sequence=(SELECT sequence FROM arrivals WHERE arrivals.item_id=conversation_inbox.item_id)`,
		`CREATE UNIQUE INDEX conversation_inbox_arrival ON conversation_inbox(arrival_sequence)`,
	}})
	ledger.Register(ledger.Migration{Version: 70, Name: "conversation-inbox", SQL: []string{
		`CREATE TABLE conversation_inbox (
			item_id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			principal_id TEXT NOT NULL, origin TEXT NOT NULL, source_ref TEXT NOT NULL,
			content_json TEXT NOT NULL, send_json TEXT NOT NULL, state TEXT NOT NULL,
			revision INTEGER NOT NULL, created_at TEXT NOT NULL, operation_id TEXT NOT NULL DEFAULT '',
			boundary TEXT NOT NULL DEFAULT '', sequence INTEGER NOT NULL DEFAULT 0, cause TEXT NOT NULL DEFAULT '',delivery_attempt_id TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX conversation_inbox_pending ON conversation_inbox(conversation_id,state,created_at,item_id)`,
		`CREATE TABLE conversation_notices (notice_id TEXT PRIMARY KEY,conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			principal_id TEXT NOT NULL,condition_key TEXT NOT NULL,body_json TEXT NOT NULL,UNIQUE(conversation_id,principal_id,condition_key))`,
		`CREATE TABLE conversation_notice_events(event_id TEXT PRIMARY KEY,notice_id TEXT NOT NULL REFERENCES conversation_notices(notice_id))`,
	}})
}
