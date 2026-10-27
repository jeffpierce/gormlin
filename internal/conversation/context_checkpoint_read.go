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
func validateCheckpointTarget(ctx context.Context, q catalogReader, target seam.ContextCheckpointTarget, requireLatest bool) error {
	current, err := coordinateTx(ctx, q, target.ConversationID)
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
	accepted, _, err := readAcceptedDispatch(ctx, q, target.OperationID)
	if err != nil {
		return err
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.OperationID != target.OperationID ||
		accepted.ConversationID != target.ConversationID || facts.ConversationID != target.ConversationID ||
		facts.ExpectedHeadID != target.HeadID || facts.ExpectedGeneration != target.Generation {
		return admissionConflict("context_checkpoint_dispatch", "The checkpoint target is not the exact accepted dispatch head.")
	}
	turns, err := readWorkingTurnsTx(ctx, nil, string(target.OperationID))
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
	if s == nil || s.ledger == nil {
		return nil, errors.New("conversation: context checkpoint store is unavailable")
	}
	if !boundedIdentity(string(target.ConversationID), 512) || !boundedIdentity(string(target.HeadID), 512) ||
		!boundedIdentity(string(target.OperationID), 512) || target.Generation < 0 {
		return nil, admissionProtocol("context_checkpoint_target", "The checkpoint read target is invalid.")
	}
	if err := validateCheckpointTarget(ctx, nil, target, false); err != nil {
		return nil, err
	}
	current, err := coordinateTx(ctx, nil, target.ConversationID)
	if err != nil {
		return nil, err
	}
	for _, cp := range hub.checkpointsOf(target.ConversationID, target.Generation) {
		if cp.CoveredGeneration == current.Generation && cp.CoveredHeadID != current.HeadID {
			continue // a head that was never this conversation's
		}
		if strings.TrimSpace(cp.Summary) == "" || len(cp.Summary) > maxContextCheckpointSummary || !boundedIdentity(cp.SourceDigest, 512) ||
			!boundedIdentity(string(cp.CreatedByOperationID), 512) || cp.CreatedAt.IsZero() {
			return nil, admissionProtocol("context_checkpoint_integrity", "A context checkpoint does not match its bounds.")
		}
		creatorMatches, e := checkpointCreatorMatches(ctx, cp)
		if e != nil {
			return nil, e
		}
		if !creatorMatches {
			return nil, admissionProtocol("context_checkpoint_creator", "A checkpoint does not match its accepted creator operation.")
		}
		if cp.WorkingOperationID != "" && cp.CoveredWorkingSequence > cp.SourceWorkingRevision {
			return nil, admissionProtocol("context_checkpoint_working_integrity", "A checkpoint has an invalid working-turn boundary.")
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

func checkpointCreatorMatches(ctx context.Context, cp seam.ContextCheckpoint) (bool, error) {
	facts, err := readDispatchFacts(ctx, cp.CreatedByOperationID)
	if err != nil || !facts.Found {
		return false, err
	}
	accepted, _, err := readAcceptedDispatch(ctx, nil, cp.CreatedByOperationID)
	if err != nil {
		return false, err
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.OperationID != cp.CreatedByOperationID || accepted.ConversationID != cp.ConversationID {
		return false, nil
	}
	return facts.ConversationID == cp.ConversationID && facts.ExpectedHeadID == cp.CoveredHeadID && facts.ExpectedGeneration == cp.CoveredGeneration, nil
}

// checkpointOperationCommitted reports whether the operation that produced a
// working source has completed (its turn is part of the transcript).
func checkpointOperationCommitted(ctx context.Context, operationID seam.OpaqueID) (bool, error) {
	facts, err := readDispatchFacts(ctx, operationID)
	if err != nil {
		return false, err
	}
	return facts.Found && facts.State == "completed" && !facts.Active, nil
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
