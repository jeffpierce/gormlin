package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) SaveNativeContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, cp seam.NativeContextCheckpoint) error {
	if s == nil {
		return errors.New("conversation: native context checkpoint store is unavailable")
	}
	if !boundedIdentity(string(cp.ID), 512) || !boundedIdentity(string(cp.SourceReceiptID), 512) ||
		!boundedIdentity(string(cp.CreatedByOperationID), 512) || target.Generation < 0 {
		return admissionProtocol("native_context_checkpoint_identity", "The native checkpoint identity is invalid.")
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("conversation: encode native context checkpoint: %w", err)
	}
	if len(raw) > maxNativeContextCheckpointJSON {
		return admissionProtocol("native_context_checkpoint_bound", "The native checkpoint exceeds its storage bound.")
	}
	live.mu.Lock()
	for _, c := range live.checkpoints {
		if c.ID == cp.ID {
			same := reflect.DeepEqual(c, cp)
			live.mu.Unlock()
			if !same {
				return admissionConflict("native_context_checkpoint_id_reused", "The checkpoint identity already names different immutable content.")
			}
			return nil
		}
	}
	live.mu.Unlock()
	if err = validateCheckpointTarget(ctx, nil, target, true); err != nil {
		return err
	}
	if err = validateNativeContextCheckpoint(ctx, nil, target, cp, true); err != nil {
		return err
	}
	live.mu.Lock()
	live.checkpoints = append(live.checkpoints, cp)
	live.mu.Unlock()
	s.log.Info("conversation.native_checkpoint.saved", "module", "conversation", "checkpoint_id", cp.ID,
		"conversation_id", cp.ConversationID, "head_id", cp.HeadID, "generation", cp.Generation, "operation_id", cp.CreatedByOperationID)
	return nil
}

var _ seam.NativeContextCheckpointStore = (*Store)(nil)
