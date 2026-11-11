package conversation

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// checkpointsOf lists a conversation's checkpoints newest-covered first.
func (h *contextHub) checkpointsOf(conversationID seam.OpaqueID, maxGeneration int) []seam.ContextCheckpoint {
	h.mu.Lock()
	var out []seam.ContextCheckpoint
	for _, cp := range h.checkpoints {
		if cp.ConversationID == conversationID && cp.CoveredGeneration <= maxGeneration {
			out = append(out, cp)
		}
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.CoveredGeneration != b.CoveredGeneration {
			return a.CoveredGeneration > b.CoveredGeneration
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID > b.ID
	})
	return out
}

// validateCheckpointTarget proves the target names the conversation's head and
// the accepted dispatch that produced it, with the working-turn revision the
// checkpoint claims. Past heads are known by generation only: a generation
// older than the current head is accepted as named.
func validateCheckpointTarget(ctx context.Context, target seam.ContextCheckpointTarget, requireLatest bool) error {
	current, err := readCoordinate(ctx, target.ConversationID)
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
		return conversationMissing("context_checkpoint_head_missing")
	}
	if err != nil {
		return err
	}
	if target.Generation > current.Generation || (target.Generation == current.Generation && target.HeadID != current.HeadID) {
		return conversationMissing("context_checkpoint_head_missing")
	}
	if requireLatest && (current.HeadID != target.HeadID || current.Generation != target.Generation) {
		return generationStale("context_checkpoint_target_stale")
	}
	facts, err := readDispatchFacts(ctx, target.OperationID)
	if err != nil {
		return err
	}
	if !facts.Found {
		return conversationMissing("context_checkpoint_dispatch_missing")
	}
	accepted, _, err := readAcceptedDispatch(ctx, target.OperationID)
	if err != nil {
		return err
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.OperationID != target.OperationID ||
		accepted.ConversationID != target.ConversationID || facts.ConversationID != target.ConversationID ||
		facts.ExpectedHeadID != target.HeadID || facts.ExpectedGeneration != target.Generation {
		return admissionConflict("context_checkpoint_dispatch", "The checkpoint target is not the exact accepted dispatch head.")
	}
	turns, err := readWorkingTurns(ctx, string(target.OperationID))
	if err != nil {
		return err
	}
	var maxSequence uint64
	if turns != nil {
		for _, turn := range turns.Turns {
			if turn.Sequence > maxSequence {
				maxSequence = turn.Sequence
			}
		}
	}
	if maxSequence != target.WorkingRevision {
		return admissionConflict("context_checkpoint_working_revision", "The working-turn revision does not match the checkpoint target.")
	}
	return nil
}

// LoadContextCheckpoint returns the newest checkpoint whose source head is an
// ancestor coordinate of target and whose working source remains attributable
// to the exact operation that produced it.
func (s *Store) LoadContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	if s == nil || s.homes == nil {
		return nil, errors.New("conversation: context checkpoint store is unavailable")
	}
	if !boundedIdentity(string(target.ConversationID), 512) || !boundedIdentity(string(target.HeadID), 512) ||
		!boundedIdentity(string(target.OperationID), 512) || target.Generation < 0 {
		return nil, admissionProtocol("context_checkpoint_target", "The checkpoint read target is invalid.")
	}
	if err := validateCheckpointTarget(ctx, target, false); err != nil {
		return nil, err
	}
	current, err := readCoordinate(ctx, target.ConversationID)
	if err != nil {
		return nil, err
	}
	for _, cp := range hub.checkpointsOf(target.ConversationID, target.Generation) {
		if cp.CoveredGeneration == current.Generation && cp.CoveredHeadID != current.HeadID {
			continue // a head that was never this conversation's
		}
		// A saved checkpoint is never a reason to refuse the turn. SaveContextCheckpoint
		// validated it when it was written; the operation that wrote it is process state
		// and is gone after a restart, so nothing here compares against it. A record
		// with no summary cannot stand in for history and is passed over, with a warning.
		if strings.TrimSpace(cp.Summary) == "" {
			s.log.Warn("conversation: context checkpoint passed over", "module", "conversation", "checkpoint_id", cp.ID,
				"conversation_id", cp.ConversationID, "covered_generation", cp.CoveredGeneration, "cause", "empty_summary",
				"effect", "an older checkpoint or the full transcript is used for this turn")
			continue
		}
		if cp.WorkingOperationID != "" && cp.WorkingOperationID != target.OperationID {
			committed, e := checkpointOperationCommitted(ctx, cp.WorkingOperationID)
			if e != nil {
				return nil, e
			}
			if !committed {
				continue
			}
		}
		found := cp
		return &found, nil
	}
	return nil, nil
}

// checkpointOperationCommitted reports whether the operation that produced a
// working source is over: completed in this process, or admitted by an earlier one.
func checkpointOperationCommitted(ctx context.Context, operationID seam.OpaqueID) (bool, error) {
	facts, err := readDispatchFacts(ctx, operationID)
	if err != nil {
		return false, err
	}
	if !facts.Found {
		// The journal holds the operations this process admitted. One it does not know was
		// admitted by an earlier process, so it is not running: its turn ended, or stopped
		// with that process. Passing its checkpoint over sent every message since the one
		// before it again (248,695 input tokens on the first request after a restart).
		return true, nil
	}
	return facts.State == "completed" && !facts.Active, nil
}

// latestCheckpointGeneration is the newest generation (>0) a checkpoint of
// source covers at or before through; 0 when none. Branch receipts report it.
func latestCheckpointGeneration(source seam.OpaqueID, through int) int {
	for _, cp := range hub.checkpointsOf(source, through) {
		if cp.CoveredGeneration > 0 {
			return cp.CoveredGeneration
		}
	}
	return 0
}
