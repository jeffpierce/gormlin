package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// Wave B shims. The ledger's conversation tables, migrations and restore are
// deleted; these names stay only so cmd/gormlin and the migration registry
// keep compiling until wave C removes their callers. A backup is a copy of
// the data root, so nothing here does any work.

const JournalRetentionMigrationVersion = 109

// JournalRetentionMigration is retired: the stream journal is in process only.
func JournalRetentionMigration() ledger.Migration {
	return ledger.Migration{Version: JournalRetentionMigrationVersion, Name: "conversation-stream-journal-retention"}
}

// TitleProvenanceMigration is retired: the title is a fact line in the transcript.
func TitleProvenanceMigration() ledger.Migration {
	return ledger.Migration{Version: 82, Name: "conversation-title-provenance"}
}

// TranscriptFileMigration is retired: the transcript file is the home.
func TranscriptFileMigration() ledger.Migration {
	return ledger.Migration{Version: 108, Name: "conversation-transcript-file-references"}
}

// TranscriptRestoreReceipt is retired with ledger restore.
type TranscriptRestoreReceipt struct {
	Root           string   `json:"root"`
	Mode           string   `json:"mode"`
	SetAsidePath   string   `json:"set_aside_path,omitempty"`
	Files          int      `json:"files"`
	FilesRewritten int      `json:"files_rewritten"`
	FilesDropped   int      `json:"files_dropped"`
	LinesKept      int      `json:"lines_kept"`
	LinesDropped   int      `json:"lines_dropped"`
	OtherEntries   int      `json:"other_entries"`
	Conversations  []string `json:"conversations,omitempty"`
}

// TranscriptRestore is retired with ledger restore; every method refuses.
type TranscriptRestore struct {
	Root, AsideDir string
	Receipt        TranscriptRestoreReceipt
}

var _ ledger.RestoreCompanion = (*TranscriptRestore)(nil)

var errRestoreRetired = errors.New("ledger restore is retired: a backup is a copy of the data root")

func (r *TranscriptRestore) Prepare(context.Context, string) error { return errRestoreRetired }
func (r *TranscriptRestore) Apply(context.Context) error           { return errRestoreRetired }
func (r *TranscriptRestore) Undo() error                           { return errRestoreRetired }

// StreamCompactionPolicy and StreamCompactionPass are retired: the stream
// journal is in process and ends with the process.
type StreamCompactionPolicy struct {
	SettledFor      time.Duration
	MaxOperations   int
	MaxDeliveryRows int
	Now             func() time.Time
}

type StreamCompactionPass struct {
	Operations         int64         `json:"operations"`
	Frames             int64         `json:"frames"`
	PayloadBytes       int64         `json:"payload_bytes"`
	Deliveries         int64         `json:"deliveries"`
	DetachedDeliveries int64         `json:"detached_deliveries"`
	HeldForDiscord     int64         `json:"held_for_discord"`
	Remaining          bool          `json:"remaining"`
	Duration           time.Duration `json:"duration"`
	FinishedAt         time.Time     `json:"finished_at"`
}

// CompactSettledStreams does nothing: there is no stored journal to compact.
func (s *Store) CompactSettledStreams(context.Context, StreamCompactionPolicy) (StreamCompactionPass, error) {
	return StreamCompactionPass{FinishedAt: time.Now().UTC()}, nil
}

// JournalFootprint reports the in-process journal.
type JournalFootprint struct {
	Frames int64 `json:"frames"`
}

func (s *Store) ReadJournalFootprint(context.Context) (JournalFootprint, error) {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	var n int64
	for _, fs := range journal.frames {
		n += int64(len(fs))
	}
	return JournalFootprint{Frames: n}, nil
}

// TranscriptMigrationReceipt and MigrateProfileTranscripts are retired: the
// ledger holds no transcript bodies to migrate.
type TranscriptMigrationReceipt struct {
	MigrationID          string `json:"migration_id"`
	LedgerIdentity       string `json:"ledger_identity"`
	BackupPath           string `json:"backup_path"`
	TranscriptRoot       string `json:"transcript_root"`
	BackupDigest         string `json:"backup_digest"`
	MessageCount         int64  `json:"message_count"`
	ResultCount          int64  `json:"result_count"`
	CorrespondenceDigest string `json:"correspondence_digest"`
	Complete             bool   `json:"complete"`
}

func MigrateProfileTranscripts(context.Context, *Store, string, string, string) (TranscriptMigrationReceipt, error) {
	return TranscriptMigrationReceipt{}, errors.New("transcript migration is retired: the transcript file is the home")
}
