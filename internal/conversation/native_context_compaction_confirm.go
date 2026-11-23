package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ConfirmNativeContextCompaction(ctx context.Context, target seam.ContextCheckpointTarget, decision seam.ContinuationDecision,
	observation seam.NativeContextCompactionObservation) (*seam.NativeContextCheckpoint, error) {
	if s == nil {
		return nil, errors.New("conversation: native context compaction store is unavailable")
	}
	live.mu.Lock()
	c, ok := live.compactions[target.OperationID]
	if !ok || c.intent.Target.ConversationID != target.ConversationID || c.intent.Target.HeadID != target.HeadID || c.intent.Target.Generation != target.Generation {
		live.mu.Unlock()
		return nil, admissionConflict("native_compaction_intent_missing", "No native compaction intent is retained for this operation and head.")
	}
	intent, state := c.intent, c.state
	live.mu.Unlock()
	if state == seam.NativeCompactionConfirmed {
		checkpoint, err := loadConfirmedCheckpoint(intent)
		if err != nil {
			return nil, err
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
	if err = validateNativeCompactionTarget(ctx, target, true); err != nil {
		return nil, err
	}
	var confirmed bool
	defer func() { // after live.mu is released: the context panel reads this checkpoint from the activity push
		if confirmed {
			notifyActivityContext(ctx, string(cp.ConversationID))
		}
	}()
	live.mu.Lock()
	defer live.mu.Unlock()
	if c.state != seam.NativeCompactionPending {
		return nil, admissionConflict("native_compaction_not_pending", "The native compaction intent changed during confirmation.")
	}
	live.checkpoints = append(live.checkpoints, cp)
	c.state, c.cause, c.updated = seam.NativeCompactionConfirmed, nil, now
	confirmed = true
	s.log.Info("conversation.native_compaction.confirmed", "module", "conversation", "operation_id", target.OperationID, "checkpoint_id", cp.ID)
	return &cp, nil
}

func loadConfirmedCheckpoint(intent seam.NativeContextCompactionIntent) (*seam.NativeContextCheckpoint, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, cp := range live.checkpoints {
		if cp.ID != intent.ReservedCheckpointID {
			continue
		}
		return &cp, nil
	}
	return nil, admissionProtocol("native_context_checkpoint_integrity", "The confirmed checkpoint is not retained.")
}
