package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) LoadNativeContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, sourceReceiptID seam.OpaqueID) (*seam.NativeContextCheckpoint, error) {
	if s == nil {
		return nil, errors.New("conversation: native context checkpoint store is unavailable")
	}
	if sourceReceiptID == "" || !boundedIdentity(string(sourceReceiptID), 512) {
		return nil, admissionProtocol("native_context_checkpoint_source", "The native checkpoint source receipt identity is invalid.")
	}
	if err := validateCheckpointTarget(ctx, nil, target, false); err != nil {
		return nil, err
	}
	live.mu.Lock()
	var found *seam.NativeContextCheckpoint
	for i := range live.checkpoints {
		c := &live.checkpoints[i]
		if c.ConversationID != target.ConversationID || c.HeadID != target.HeadID || c.Generation != target.Generation || c.SourceReceiptID != sourceReceiptID {
			continue
		}
		if found == nil || !c.CreatedAt.Before(found.CreatedAt) {
			found = c
		}
	}
	var cp seam.NativeContextCheckpoint
	if found != nil {
		cp = *found
	}
	live.mu.Unlock()
	if found == nil {
		return nil, nil
	}
	if err := validateNativeContextCheckpoint(ctx, nil, target, cp, false); err != nil {
		return nil, err
	}
	return &cp, nil
}
