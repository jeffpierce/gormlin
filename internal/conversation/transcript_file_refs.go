package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func writeTranscriptRefTx(ctx context.Context, tx *ledger.WriteTx, conversationID, kind, recordID string, generation int64, ref TranscriptFileRef) error {
	if conversationID == "" || kind == "" || recordID == "" || generation < 0 || ref.TranscriptID == "" || ref.EntryID == "" || ref.Digest == "" {
		return errors.New("incomplete transcript file reference")
	}
	_, err := tx.Exec(ctx, `INSERT INTO conversation_transcript_file_refs
		(conversation_id, record_kind, record_id, conversation_generation, transcript_id, entry_id, digest, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP) ON CONFLICT(conversation_id, record_kind, record_id) DO NOTHING`,
		conversationID, kind, recordID, generation, ref.TranscriptID, ref.EntryID, ref.Digest)
	if err != nil {
		return fmt.Errorf("write transcript file reference: %w", err)
	}
	got, err := readTranscriptRef(ctx, tx, conversationID, kind, recordID)
	if err != nil {
		return err
	}
	if got != ref {
		return fmt.Errorf("transcript file reference conflict for %s/%s", kind, recordID)
	}
	return nil
}

func readTranscriptRef(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, conversationID, kind, recordID string) (TranscriptFileRef, error) {
	var ref TranscriptFileRef
	err := q.QueryRow(ctx, `SELECT transcript_id, entry_id, digest FROM conversation_transcript_file_refs
		WHERE conversation_id = ? AND record_kind = ? AND record_id = ?`, conversationID, kind, recordID).
		Scan(&ref.TranscriptID, &ref.EntryID, &ref.Digest)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: %w", err)
	}
	return ref, nil
}

func requireFileRefManagerWhenReferenced(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, conversationID, kind, recordID string, files *TranscriptFiles) error {
	if files != nil {
		return nil
	}
	var tableCount int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='conversation_transcript_file_refs'`).Scan(&tableCount); err != nil {
		return err
	}
	if tableCount == 0 {
		return nil
	}
	var references int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_transcript_file_refs WHERE conversation_id=? AND record_kind=? AND record_id=?`, conversationID, kind, recordID).Scan(&references); err != nil {
		return err
	}
	if references != 0 {
		return fmt.Errorf("canonical transcript file manager is required for %s %s", kind, recordID)
	}
	return nil
}
