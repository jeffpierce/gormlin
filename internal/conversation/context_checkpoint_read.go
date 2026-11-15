package conversation

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	return s.selectContextCheckpoint(ctx, current, target.Generation, target.OperationID)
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
