package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// RelocateCopiedProfileTranscriptRoot adopts already-file-backed transcript
// files copied into a verified profile copy. Every retained reference is read
// and digest-checked at the destination before the durable root is switched.
func RelocateCopiedProfileTranscriptRoot(ctx context.Context, store *Store, copiedProfileRoot, destinationRoot string) error {
	if store == nil || store.ledger == nil || !filepath.IsAbs(copiedProfileRoot) || !filepath.IsAbs(destinationRoot) {
		return errors.New("transcript relocation requires an open copied-profile ledger and absolute roots")
	}
	copiedProfileRoot, destinationRoot = filepath.Clean(copiedProfileRoot), filepath.Clean(destinationRoot)
	if !pathWithin(copiedProfileRoot, store.ledger.Path()) || !pathWithin(copiedProfileRoot, destinationRoot) {
		return errors.New("transcript relocation ledger and destination must remain inside the explicit copied-profile root")
	}
	if err := requireTranscriptFileSchema(ctx, store.ledger); err != nil {
		return err
	}
	read, err := store.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var sourceRoot, sourceKind string
	var migrationID sql.NullString
	err = read.QueryRow(ctx, `SELECT transcript_root,source_kind,migration_id FROM conversation_transcript_file_authority WHERE ledger_identity=?`, store.ledger.Identity()).Scan(&sourceRoot, &sourceKind, &migrationID)
	if err != nil {
		_ = read.Close()
		return fmt.Errorf("read source transcript authority: %w", err)
	}
	if filepath.Clean(sourceRoot) == destinationRoot {
		_ = read.Close()
		return errors.New("transcript authority already uses the destination root")
	}
	files, err := NewTranscriptFiles(destinationRoot)
	if err != nil {
		_ = read.Close()
		return err
	}
	rows, err := read.Query(ctx, `SELECT conversation_id,record_kind,record_id,transcript_id,entry_id,digest FROM conversation_transcript_file_refs ORDER BY conversation_id,record_kind,record_id`)
	if err != nil {
		_ = read.Close()
		return err
	}
	var links []string
	for rows.Next() {
		var conversationID, kind, recordID string
		ref := TranscriptFileRef{}
		if err := rows.Scan(&conversationID, &kind, &recordID, &ref.TranscriptID, &ref.EntryID, &ref.Digest); err != nil {
			_ = rows.Close()
			_ = read.Close()
			return err
		}
		if kind == "message" {
			message, err := files.ReadMessage(ctx, conversationID, ref)
			if err != nil {
				_ = rows.Close()
				_ = read.Close()
				return fmt.Errorf("verify relocated message %s: %w", recordID, err)
			}
			if message.MessageID != recordID || message.ConversationID != conversationID {
				_ = rows.Close()
				_ = read.Close()
				return fmt.Errorf("relocated message coordinates disagree for %s", recordID)
			}
		} else if kind == "result" {
			if _, err := files.ReadEntry(ctx, conversationID, ref); err != nil {
				_ = rows.Close()
				_ = read.Close()
				return fmt.Errorf("verify relocated result %s: %w", recordID, err)
			}
		} else {
			_ = rows.Close()
			_ = read.Close()
			return fmt.Errorf("unknown transcript reference kind %q", kind)
		}
		links = append(links, strings.Join([]string{conversationID, kind, recordID, ref.TranscriptID, ref.EntryID, ref.Digest}, "\x00"))
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = read.Close()
		return err
	}
	_ = rows.Close()
	if err := read.Close(); err != nil {
		return err
	}
	sort.Strings(links)
	sum := sha256.Sum256([]byte(strings.Join(links, "\n")))
	contentDigest := hex.EncodeToString(sum[:])
	relocationID := digestID(strings.Join([]string{store.ledger.Identity(), sourceRoot, destinationRoot, contentDigest}, "\x00"))
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO conversation_transcript_file_relocations(relocation_id,ledger_identity,source_root,destination_root,content_digest,completed_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT(ledger_identity,destination_root) DO NOTHING`, relocationID, store.ledger.Identity(), sourceRoot, destinationRoot, contentDigest, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	var savedSource, savedDigest string
	if err := tx.QueryRow(ctx, `SELECT source_root,content_digest FROM conversation_transcript_file_relocations WHERE ledger_identity=? AND destination_root=?`, store.ledger.Identity(), destinationRoot).Scan(&savedSource, &savedDigest); err != nil {
		return err
	}
	if savedSource != sourceRoot || savedDigest != contentDigest {
		return errors.New("transcript relocation retry differs from its verified copied files")
	}
	_, err = tx.Exec(ctx, `UPDATE conversation_transcript_file_authority SET transcript_root=?,initialized_at=?,source_kind='relocated-profile',migration_id=NULL WHERE ledger_identity=? AND transcript_root=?`, destinationRoot, time.Now().UTC().Format(time.RFC3339Nano), store.ledger.Identity(), sourceRoot)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := replaceTranscriptFilesForLedger(store.ledger, sourceRoot, files); err != nil {
		return err
	}
	store.transcriptFiles = files
	return nil
}
