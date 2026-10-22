package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ConfirmNativeContextCompaction(ctx context.Context, target seam.ContextCheckpointTarget, decision seam.ContinuationDecision,
	observation seam.NativeContextCompactionObservation) (*seam.NativeContextCheckpoint, error) {
	if s == nil || s.ledger == nil {
		return nil, errors.New("conversation: native context compaction store is unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var raw, state string
	err = tx.QueryRow(ctx, `SELECT intent_json,state FROM conversation_native_context_compaction_intents WHERE operation_id=? AND conversation_id=? AND head_id=? AND generation=?`,
		string(target.OperationID), string(target.ConversationID), string(target.HeadID), target.Generation).Scan(&raw, &state)
	if err != nil {
		return nil, err
	}
	var intent seam.NativeContextCompactionIntent
	if len(raw) > maxNativeContextCheckpointJSON || json.Unmarshal([]byte(raw), &intent) != nil || !sameIntentTarget(intent.Target, target) ||
		!reflect.DeepEqual(intent.Decision, decision) {
		return nil, admissionConflict("native_compaction_intent_changed", "The confirmed compaction does not match its retained intent.")
	}
	if state == seam.NativeCompactionConfirmed {
		checkpoint, loadErr := loadConfirmedCheckpoint(ctx, tx, intent)
		if loadErr != nil {
			return nil, loadErr
		}
		if !reflect.DeepEqual(checkpoint.Observation, observation) {
			return nil, admissionConflict("native_compaction_confirmation_changed", "The confirmed observation is immutable and cannot be replaced.")
		}
		return checkpoint, nil
	}
	if state != seam.NativeCompactionPending {
		return nil, admissionConflict("native_compaction_not_pending", "The native compaction intent is no longer eligible for confirmation.")
	}
	now := time.Now().UTC()
	cp := seam.NativeContextCheckpoint{ID: intent.ReservedCheckpointID, ConversationID: target.ConversationID, HeadID: target.HeadID,
		Generation: target.Generation, CreatedByOperationID: target.OperationID, SourceReceiptID: decision.SourceReceipt,
		SourceSession: *decision.Session, Observation: observation, CreatedAt: now}
	cpRaw, err := json.Marshal(cp)
	if err != nil || len(cpRaw) > maxNativeContextCheckpointJSON {
		return nil, admissionProtocol("native_context_checkpoint_bound", "The native checkpoint exceeds its storage bound.")
	}
	if err = validateNativeCompactionTarget(ctx, tx, target, true); err != nil {
		return nil, err
	}
	if err = validateNativeContextCheckpoint(ctx, tx, target, cp, true); err != nil {
		return nil, err
	}
	created := now.Format("2006-01-02T15:04:05.999999999Z07:00")
	_, err = tx.Exec(ctx, `INSERT INTO conversation_native_context_checkpoints(
		checkpoint_id,conversation_id,head_id,generation,created_by_operation_id,source_receipt_id,checkpoint_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, string(cp.ID), string(cp.ConversationID), string(cp.HeadID), cp.Generation, string(cp.CreatedByOperationID),
		string(cp.SourceReceiptID), string(cpRaw), created)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE conversation_native_context_compaction_intents SET state='confirmed',cause_json=NULL,updated_at=? WHERE operation_id=? AND state='pending'`,
		created, string(target.OperationID))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &cp, nil
}

func loadConfirmedCheckpoint(ctx context.Context, q catalogReader, intent seam.NativeContextCompactionIntent) (*seam.NativeContextCheckpoint, error) {
	var raw string
	if err := q.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_native_context_checkpoints WHERE checkpoint_id=?`, string(intent.ReservedCheckpointID)).Scan(&raw); err != nil {
		return nil, err
	}
	if len(raw) > maxNativeContextCheckpointJSON {
		return nil, admissionProtocol("native_context_checkpoint_storage_bound", "The native checkpoint exceeds its storage bound.")
	}
	var cp seam.NativeContextCheckpoint
	if json.Unmarshal([]byte(raw), &cp) != nil || cp.CreatedByOperationID != intent.Target.OperationID || cp.SourceReceiptID != intent.Decision.SourceReceipt {
		return nil, admissionProtocol("native_context_checkpoint_integrity", "The confirmed checkpoint does not match its retained intent.")
	}
	return &cp, nil
}
