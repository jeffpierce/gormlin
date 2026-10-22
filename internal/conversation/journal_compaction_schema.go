package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// JournalRetentionMigrationVersion bounds the stream-delta journal. It
// follows the transcript-file references (108).
const JournalRetentionMigrationVersion = 109

// JournalRetentionMigration adds the indexes a frame delete needs (SQLite
// checks every child table by frame_id when a frame row goes; without an
// index that is a full scan per deleted row) and the durable receipt that
// says which settled operations had their delta frames compacted. It
// changes no existing row: older builds read the same tables, and a delta
// frame that is gone is named by its operation's receipt row.
func JournalRetentionMigration() ledger.Migration {
	return ledger.Migration{Version: JournalRetentionMigrationVersion, Name: "conversation-stream-journal-retention", SQL: []string{
		`CREATE INDEX IF NOT EXISTS frame_deliveries_frame ON frame_deliveries(frame_id)`,
		`CREATE INDEX IF NOT EXISTS discord_frame_deliveries_frame ON discord_frame_deliveries(frame_id)`,
		`CREATE TABLE conversation_frame_compactions (
			operation_id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			compacted_at TEXT NOT NULL,
			frames_removed INTEGER NOT NULL CHECK(frames_removed>=0),
			payload_bytes_removed INTEGER NOT NULL CHECK(payload_bytes_removed>=0),
			deliveries_removed INTEGER NOT NULL CHECK(deliveries_removed>=0),
			first_sequence INTEGER NULL,
			last_sequence INTEGER NULL
		)`,
	}}
}
