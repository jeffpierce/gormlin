package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BeginNativeContextCompaction(ctx context.Context, intent seam.NativeContextCompactionIntent) error {
	if s == nil {
		return errors.New("conversation: native context compaction store is unavailable")
	}
	raw, err := json.Marshal(intent)
	if err != nil || len(raw) > maxNativeContextCheckpointJSON {
		return admissionProtocol("native_compaction_intent_bound", "The native compaction intent is invalid or exceeds its storage bound.")
	}
	target := intent.Target
	if err = validateNativeCompactionIntent(ctx, nil, intent); err != nil {
		return err
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	if _, exists := live.compactions[target.OperationID]; exists {
		return admissionConflict("native_compaction_operation_reused", "This accepted operation already has a native compaction intent and cannot issue again.")
	}
	for _, c := range live.compactions {
		t := c.intent.Target
		if isUnresolvedCompaction(c.state) && t.ConversationID == target.ConversationID && t.HeadID == target.HeadID &&
			t.Generation == target.Generation && c.intent.Decision.SourceReceipt == intent.Decision.SourceReceipt {
			return admissionConflict("native_compaction_source_unresolved", "An earlier native compaction on this accepted source has an unresolved effect.")
		}
	}
	now := intent.CreatedAt.UTC()
	live.compactions[target.OperationID] = &liveCompaction{intent: intent, state: seam.NativeCompactionPending, created: now, updated: now}
	s.log.Info("conversation.native_compaction.begun", "module", "conversation", "operation_id", target.OperationID,
		"conversation_id", target.ConversationID, "head_id", target.HeadID, "generation", target.Generation, "state", seam.NativeCompactionPending)
	return nil
}

func (s *Store) ResolveNativeContextCompaction(ctx context.Context, target seam.ContextCheckpointTarget, state string, cause *seam.UnderlyingCause) error {
	if s == nil {
		return errors.New("conversation: native context compaction store is unavailable")
	}
	if state != seam.NativeCompactionUnknown && state != seam.NativeCompactionRefused {
		return admissionProtocol("native_compaction_outcome", "The native compaction outcome is invalid.")
	}
	if _, err := boundedCompactionCause(cause); err != nil {
		return err
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	c, ok := live.compactions[target.OperationID]
	if !ok || c.intent.Target.ConversationID != target.ConversationID || c.intent.Target.HeadID != target.HeadID || c.intent.Target.Generation != target.Generation {
		return admissionConflict("native_compaction_intent_missing", "No native compaction intent is retained for this operation and head.")
	}
	if c.state == state && reflectCause(c.cause, cause) {
		return nil
	}
	if c.state != seam.NativeCompactionPending {
		return admissionConflict("native_compaction_outcome_changed", "The retained native compaction outcome is already final.")
	}
	c.state, c.cause, c.updated = state, cause, time.Now().UTC()
	s.log.Info("conversation.native_compaction.resolved", "module", "conversation", "operation_id", target.OperationID, "state", state, "cause_type", cause.Type)
	return nil
}

func reflectCause(a, b *seam.UnderlyingCause) bool {
	if a == nil || b == nil {
		return a == b
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
