package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BeginNativeContextCompaction(ctx context.Context, intent seam.NativeContextCompactionIntent) error {
	if s == nil || s.ledger == nil {
		return errors.New("conversation: native context compaction store is unavailable")
	}
	raw, err := json.Marshal(intent)
	if err != nil || len(raw) > maxNativeContextCheckpointJSON {
		return admissionProtocol("native_compaction_intent_bound", "The native compaction intent is invalid or exceeds its storage bound.")
	}
	target := intent.Target
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = validateNativeCompactionIntent(ctx, tx, intent); err != nil {
		return err
	}
	var prior string
	err = tx.QueryRow(ctx, `SELECT intent_json FROM conversation_native_context_compaction_intents WHERE operation_id=?`, string(target.OperationID)).Scan(&prior)
	if err == nil {
		return admissionConflict("native_compaction_operation_reused", "This accepted operation already has a native compaction intent and cannot issue again.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = validateNativeCompactionTarget(ctx, tx, target, true); err != nil {
		return err
	}
	var unresolved string
	err = tx.QueryRow(ctx, `SELECT operation_id FROM conversation_native_context_compaction_intents
		WHERE conversation_id=? AND head_id=? AND generation=? AND source_receipt_id=? AND state IN ('pending','unknown')`,
		string(target.ConversationID), string(target.HeadID), target.Generation, string(intent.Decision.SourceReceipt)).Scan(&unresolved)
	if err == nil {
		return admissionConflict("native_compaction_source_unresolved", "An earlier native compaction on this accepted source has an unresolved effect.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	now := intent.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	_, err = tx.Exec(ctx, `INSERT INTO conversation_native_context_compaction_intents(
		operation_id,conversation_id,head_id,generation,source_receipt_id,intent_json,state,cause_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,'pending',NULL,?,?)`, string(target.OperationID), string(target.ConversationID), string(target.HeadID),
		target.Generation, string(intent.Decision.SourceReceipt), string(raw), now, now)
	if err != nil {
		return fmt.Errorf("conversation: retain native compaction intent: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ResolveNativeContextCompaction(ctx context.Context, target seam.ContextCheckpointTarget, state string, cause *seam.UnderlyingCause) error {
	if s == nil || s.ledger == nil {
		return errors.New("conversation: native context compaction store is unavailable")
	}
	if state != seam.NativeCompactionUnknown && state != seam.NativeCompactionRefused {
		return admissionProtocol("native_compaction_outcome", "The native compaction outcome is invalid.")
	}
	causeRaw, err := boundedCompactionCause(cause)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old, oldCause string
	err = tx.QueryRow(ctx, `SELECT state,COALESCE(cause_json,'') FROM conversation_native_context_compaction_intents WHERE operation_id=? AND conversation_id=? AND head_id=? AND generation=?`,
		string(target.OperationID), string(target.ConversationID), string(target.HeadID), target.Generation).Scan(&old, &oldCause)
	if err != nil {
		return err
	}
	if old == state && oldCause == causeRaw {
		return nil
	}
	if old != seam.NativeCompactionPending {
		return admissionConflict("native_compaction_outcome_changed", "The retained native compaction outcome is already final.")
	}
	var encoded any
	if causeRaw != "" {
		encoded = causeRaw
	}
	_, err = tx.Exec(ctx, `UPDATE conversation_native_context_compaction_intents SET state=?,cause_json=?,updated_at=? WHERE operation_id=? AND state='pending'`,
		state, encoded, time.Now().UTC().Format("2006-01-02T15:04:05.999999999Z07:00"), string(target.OperationID))
	if err != nil {
		return err
	}
	return tx.Commit()
}
