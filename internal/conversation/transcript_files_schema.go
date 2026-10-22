package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// TranscriptFileMigration is registered by production migration composition
// after the shared host sequence. Tests that do not opt into transcript files
// keep their existing standalone migration set.
func TranscriptFileMigration() ledger.Migration {
	return ledger.Migration{Version: 108, Name: "conversation-transcript-file-references", SQL: []string{
		`CREATE TABLE conversation_transcript_file_refs (
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 record_kind TEXT NOT NULL CHECK(record_kind IN ('message','result')),
		 record_id TEXT NOT NULL,
		 conversation_generation INTEGER NOT NULL,
		 transcript_id TEXT NOT NULL,
		 entry_id TEXT NOT NULL,
		 digest TEXT NOT NULL,
		 created_at TEXT NOT NULL,
		 PRIMARY KEY(conversation_id,record_kind,record_id)
		)`,
		`CREATE INDEX conversation_transcript_file_refs_entry_idx ON conversation_transcript_file_refs(transcript_id,entry_id)`,
		`CREATE TABLE conversation_transcript_migrations (
		 migration_id TEXT PRIMARY KEY,
		 ledger_identity TEXT NOT NULL,
		 source_backup_path TEXT NOT NULL,
		 transcript_root TEXT NOT NULL,
		 backup_digest TEXT NOT NULL,
		 started_at TEXT NOT NULL,
		 completed_at TEXT,
		 message_count INTEGER NOT NULL DEFAULT 0,
		 result_count INTEGER NOT NULL DEFAULT 0,
		 correspondence_digest TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE conversation_transcript_file_authority (
		 ledger_identity TEXT PRIMARY KEY,
		 transcript_root TEXT NOT NULL,
		 initialized_at TEXT NOT NULL,
		 source_kind TEXT NOT NULL CHECK(source_kind IN ('fresh','copied-profile','relocated-profile')),
		 migration_id TEXT
		)`,
		`CREATE TABLE conversation_transcript_file_relocations (
		 relocation_id TEXT PRIMARY KEY,
		 ledger_identity TEXT NOT NULL,
		 source_root TEXT NOT NULL,
		 destination_root TEXT NOT NULL,
		 content_digest TEXT NOT NULL,
		 completed_at TEXT NOT NULL,
		 UNIQUE(ledger_identity,destination_root)
		)`,
	}}
}
