package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func requireTranscriptFileSchema(ctx context.Context, l *ledger.Ledger) error {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return fmt.Errorf("conversation transcript files require migrated reference schema (108): %w", err)
	}
	defer read.Close()
	var count int
	err = read.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN
		('conversation_transcript_file_refs','conversation_transcript_migrations','conversation_transcript_file_authority','conversation_transcript_file_relocations')`).Scan(&count)
	if err != nil {
		return fmt.Errorf("conversation transcript files require migrated reference schema (108): %w", err)
	}
	if count != 4 {
		return fmt.Errorf("conversation transcript files require migrated reference schema (108); found %d of 4 required tables", count)
	}
	return nil
}

// recordTranscriptRoot writes the folder this run reads transcripts from:
// always <data root>/transcripts. Nothing compares it to an earlier value, so
// a copied or moved profile opens its own transcripts.
func recordTranscriptRoot(ctx context.Context, l *ledger.Ledger, root string) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("record transcript folder: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO conversation_transcript_file_authority(ledger_identity,transcript_root,initialized_at,source_kind) VALUES(?,?,?,'fresh')
		ON CONFLICT(ledger_identity) DO UPDATE SET transcript_root=excluded.transcript_root`, l.Identity(), root, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("record transcript folder: %w", err)
	}
	return tx.Commit()
}
