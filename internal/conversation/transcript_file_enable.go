package conversation

import (
	"context"
	"database/sql"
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

func requireTranscriptFileCoverage(ctx context.Context, l *ledger.Ledger, transcriptRoot string) error {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return fmt.Errorf("check transcript file coverage: %w", err)
	}
	defer read.Close()
	var messages, messageRefs, results, resultRefs int64
	err = read.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM messages),
		(SELECT COUNT(*) FROM conversation_transcript_file_refs WHERE record_kind='message'),
		(SELECT COUNT(*) FROM conversation_frames WHERE event_key='result' AND schema_version='gormlin.message.result.v1'),
		(SELECT COUNT(*) FROM conversation_transcript_file_refs WHERE record_kind='result')`).
		Scan(&messages, &messageRefs, &results, &resultRefs)
	if err != nil {
		return fmt.Errorf("check transcript file coverage: %w", err)
	}
	if messages != messageRefs || results != resultRefs {
		return fmt.Errorf("conversation transcript file coverage is incomplete: messages %d/%d, results %d/%d", messageRefs, messages, resultRefs, results)
	}
	return validateOrInitializeTranscriptFileAuthority(ctx, l, transcriptRoot, messages+results)
}

// validateOrInitializeTranscriptFileAuthority fences the selected file root
// durably. An empty profile may initialize as fresh; a non-empty profile must
// have completed the explicit copied-profile migration. This marker is
// authority setup, not a claim that legacy SQL data was migrated.
func validateOrInitializeTranscriptFileAuthority(ctx context.Context, l *ledger.Ledger, root string, bodyCount int64) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("initialize transcript file authority: %w", err)
	}
	defer tx.Rollback()
	var savedRoot, sourceKind string
	var migrationID *string
	err = tx.QueryRow(ctx, `SELECT transcript_root,source_kind,migration_id FROM conversation_transcript_file_authority WHERE ledger_identity=?`, l.Identity()).Scan(&savedRoot, &sourceKind, &migrationID)
	if err == nil {
		if savedRoot != root {
			return fmt.Errorf("conversation transcript authority root changed from %q to %q", savedRoot, root)
		}
		if sourceKind == "copied-profile" {
			if migrationID == nil || *migrationID == "" {
				return fmt.Errorf("copied-profile transcript authority has no migration receipt")
			}
			var completed int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_transcript_migrations WHERE migration_id=? AND ledger_identity=? AND transcript_root=? AND completed_at IS NOT NULL`, *migrationID, l.Identity(), root).Scan(&completed); err != nil {
				return err
			}
			if completed != 1 {
				return fmt.Errorf("copied-profile transcript authority has no completed matching migration")
			}
		} else if sourceKind == "relocated-profile" {
			var completed int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_transcript_file_relocations WHERE ledger_identity=? AND destination_root=? AND completed_at<>''`, l.Identity(), root).Scan(&completed); err != nil {
				return err
			}
			if completed != 1 {
				return fmt.Errorf("relocated transcript authority has no completed matching relocation receipt")
			}
		} else if sourceKind != "fresh" {
			return fmt.Errorf("unknown transcript authority source kind %q", sourceKind)
		}
		if sourceKind == "fresh" && bodyCount > 0 {
			var refs, bodies int64
			if err := tx.QueryRow(ctx, `SELECT
			 (SELECT COUNT(*) FROM conversation_transcript_file_refs),
			 (SELECT COUNT(*) FROM messages)+(SELECT COUNT(*) FROM conversation_frames WHERE event_key='result' AND schema_version='gormlin.message.result.v1')`).Scan(&refs, &bodies); err != nil {
				return err
			}
			if refs != bodies {
				return fmt.Errorf("fresh transcript authority coverage is incomplete: %d/%d references", refs, bodies)
			}
		}
		return tx.Commit()
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("read transcript file authority marker: %w", err)
	}
	if bodyCount != 0 {
		return fmt.Errorf("existing transcript bodies require completed copied-profile migration before file authority can be enabled")
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_transcript_file_authority(ledger_identity,transcript_root,initialized_at,source_kind) VALUES(?,?,?,'fresh')`, l.Identity(), root, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("initialize fresh transcript file authority: %w", err)
	}
	return tx.Commit()
}
