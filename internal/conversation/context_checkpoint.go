package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxContextCheckpointSummary = 256 << 10

// SaveContextCheckpoint adds an immutable prompt projection to the context
// state and appends it to context/checkpoints.jsonl, so it is still in force
// after a restart (loadContextCheckpoints). It never updates transcript,
// dispatch, or working-turn state.
func (s *Store) SaveContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, checkpoint seam.ContextCheckpoint) error {
	if s == nil || s.homes == nil {
		return errors.New("conversation: context checkpoint store is unavailable")
	}
	if err := validateContextCheckpoint(target, checkpoint); err != nil {
		return err
	}
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return fmt.Errorf("conversation: encode context checkpoint: %w", err)
	}
	if len(raw) > maxJournalPayload {
		return admissionProtocol("context_checkpoint_storage_bound", "The checkpoint exceeds the durable context-record bound.")
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	if _, ok := hub.checkpointByID(checkpoint.ID); ok {
		return nil
	}
	if err = validateCheckpointTarget(ctx, target, true); err != nil {
		return err
	}
	if err = s.homes.Files.AppendJSONL(contextCheckpointFile, checkpoint); err != nil {
		return fmt.Errorf("conversation: save context checkpoint: %w", err)
	}
	hub.mu.Lock()
	hub.checkpoints = append(hub.checkpoints, checkpoint)
	hub.mu.Unlock()
	s.log.Info("conversation: context checkpoint saved", "module", "conversation", "checkpoint_id", checkpoint.ID,
		"conversation_id", checkpoint.ConversationID, "covered_generation", checkpoint.CoveredGeneration,
		"operation_id", target.OperationID, "summary_bytes", len(checkpoint.Summary))
	return nil
}

func (h *contextHub) checkpointByID(id seam.OpaqueID) (seam.ContextCheckpoint, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, cp := range h.checkpoints {
		if cp.ID == id {
			return cp, true
		}
	}
	return seam.ContextCheckpoint{}, false
}

func validateContextCheckpoint(target seam.ContextCheckpointTarget, cp seam.ContextCheckpoint) error {
	if !boundedIdentity(string(cp.ID), 512) || !boundedIdentity(string(cp.ConversationID), 512) ||
		!boundedIdentity(string(cp.CoveredHeadID), 512) || !boundedIdentity(string(cp.CreatedByOperationID), 512) ||
		!boundedIdentity(string(target.ConversationID), 512) || !boundedIdentity(string(target.HeadID), 512) ||
		!boundedIdentity(string(target.OperationID), 512) || target.Generation < 0 || cp.CoveredGeneration < 0 {
		return admissionProtocol("context_checkpoint_identity", "The checkpoint or target identity is invalid.")
	}
	if strings.TrimSpace(cp.Summary) == "" || len(cp.Summary) > maxContextCheckpointSummary {
		return admissionProtocol("context_checkpoint_bounds", "The checkpoint summary is empty or exceeds its storage bound.")
	}
	if cp.WorkingOperationID == "" {
		if cp.CoveredWorkingSequence != 0 || cp.SourceWorkingRevision != 0 {
			return admissionProtocol("context_checkpoint_working_shape", "Working-turn checkpoint coordinates are incomplete.")
		}
	}
	if len(cp.SummaryUsageAttemptIDs) > 256 {
		return admissionProtocol("context_checkpoint_usage_bound", "The checkpoint names too many summary usage attempts.")
	}
	for _, id := range cp.SummaryUsageAttemptIDs {
		if !boundedIdentity(string(id), 512) {
			return admissionProtocol("context_checkpoint_usage_id", "A checkpoint summary usage identity is invalid.")
		}
	}
	if cp.CreatedAt.IsZero() {
		return admissionProtocol("context_checkpoint_created_at", "The checkpoint creation time is missing.")
	}
	return nil
}

var _ seam.ContextCheckpointStore = (*Store)(nil)
