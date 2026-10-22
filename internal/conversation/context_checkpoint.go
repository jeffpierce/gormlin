package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxContextCheckpointSummary = 256 << 10

// SaveContextCheckpoint durably adds an immutable prompt projection. It never
// updates transcript, dispatch, or working-turn state.
func (s *Store) SaveContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, checkpoint seam.ContextCheckpoint) error {
	if s == nil || s.ledger == nil {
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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous string
	err = tx.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_context_checkpoints WHERE checkpoint_id=?`, string(checkpoint.ID)).Scan(&previous)
	if err == nil {
		if previous != string(raw) {
			return admissionConflict("context_checkpoint_id_reused", "The checkpoint identity already names different immutable content.")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = validateCheckpointTarget(ctx, tx, target, true); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_context_checkpoints(
		checkpoint_id,conversation_id,covered_head_id,covered_generation,working_operation_id,
		covered_working_sequence,source_working_revision,source_digest,checkpoint_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, string(checkpoint.ID), string(checkpoint.ConversationID), string(checkpoint.CoveredHeadID),
		checkpoint.CoveredGeneration, string(checkpoint.WorkingOperationID), checkpoint.CoveredWorkingSequence,
		checkpoint.SourceWorkingRevision, checkpoint.SourceDigest, string(raw), checkpoint.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"))
	if err != nil {
		return fmt.Errorf("conversation: save context checkpoint: %w", err)
	}
	return tx.Commit()
}

func validateContextCheckpoint(target seam.ContextCheckpointTarget, cp seam.ContextCheckpoint) error {
	if !boundedIdentity(string(cp.ID), 512) || !boundedIdentity(string(cp.ConversationID), 512) ||
		!boundedIdentity(string(cp.CoveredHeadID), 512) || !boundedIdentity(string(cp.CreatedByOperationID), 512) ||
		!boundedIdentity(string(target.ConversationID), 512) || !boundedIdentity(string(target.HeadID), 512) ||
		!boundedIdentity(string(target.OperationID), 512) || target.Generation < 0 || cp.CoveredGeneration < 0 {
		return admissionProtocol("context_checkpoint_identity", "The checkpoint or target identity is invalid.")
	}
	if cp.ConversationID != target.ConversationID || cp.CoveredHeadID != target.HeadID || cp.CoveredGeneration != target.Generation || cp.CreatedByOperationID != target.OperationID {
		return admissionConflict("context_checkpoint_target", "The checkpoint does not match its accepted target.")
	}
	if strings.TrimSpace(cp.Summary) == "" || len(cp.Summary) > maxContextCheckpointSummary || !boundedIdentity(cp.SourceDigest, 512) {
		return admissionProtocol("context_checkpoint_bounds", "The checkpoint summary or source digest is empty or exceeds its storage bound.")
	}
	if cp.WorkingOperationID == "" {
		if cp.CoveredWorkingSequence != 0 || cp.SourceWorkingRevision != 0 {
			return admissionProtocol("context_checkpoint_working_shape", "Working-turn checkpoint coordinates are incomplete.")
		}
	} else if cp.WorkingOperationID != target.OperationID || cp.CoveredWorkingSequence > cp.SourceWorkingRevision || cp.SourceWorkingRevision != target.WorkingRevision {
		return admissionConflict("context_checkpoint_working_target", "The working-turn checkpoint does not match its accepted operation revision.")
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

func validateCheckpointTarget(ctx context.Context, q catalogReader, target seam.ContextCheckpointTarget, requireLatest bool) error {
	var exists int
	err := q.QueryRow(ctx, `SELECT 1 FROM conversation_heads WHERE conversation_id=? AND head_id=? AND generation=?`,
		string(target.ConversationID), string(target.HeadID), target.Generation).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationMissing("context_checkpoint_head_missing")
	}
	if err != nil {
		return err
	}
	var conversation, head string
	var generation int
	err = q.QueryRow(ctx, `SELECT conversation_id,head_id,generation FROM conversation_heads WHERE conversation_id=? ORDER BY generation DESC,head_id DESC LIMIT 1`, string(target.ConversationID)).Scan(&conversation, &head, &generation)
	if err != nil {
		return err
	}
	if requireLatest && (head != string(target.HeadID) || generation != target.Generation) {
		return generationStale("context_checkpoint_target_stale")
	}
	var raw, dispatchConversation, dispatchHead string
	var dispatchGeneration int
	err = q.QueryRow(ctx, `SELECT accepted_json,conversation_id,expected_head_id,expected_generation FROM dispatch_intents WHERE operation_id=?`, string(target.OperationID)).Scan(&raw, &dispatchConversation, &dispatchHead, &dispatchGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationMissing("context_checkpoint_dispatch_missing")
	}
	if err != nil {
		return err
	}
	var accepted seam.Accepted
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &accepted) != nil ||
		accepted.State != seam.AcceptanceAccepted || accepted.OperationID != target.OperationID ||
		accepted.ConversationID != target.ConversationID ||
		dispatchConversation != string(target.ConversationID) || dispatchHead != string(target.HeadID) || dispatchGeneration != target.Generation {
		return admissionConflict("context_checkpoint_dispatch", "The checkpoint target is not the exact accepted dispatch head.")
	}
	var maxSequence uint64
	if err = q.QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?`, string(target.OperationID)).Scan(&maxSequence); err != nil {
		return err
	}
	if maxSequence != target.WorkingRevision {
		return admissionConflict("context_checkpoint_working_revision", "The durable working-turn revision does not match the checkpoint target.")
	}
	return nil
}

var _ seam.ContextCheckpointStore = (*Store)(nil)
