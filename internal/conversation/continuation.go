package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readContinuation assembles what the next native turn needs: the native
// session it continues (the head's own native_session line, or the newest
// earlier line with where it was found; none when no line was ever written),
// the process's pending provider attempts, any recovery grant and any native
// abandonment of this head.
func readContinuation(ctx context.Context, files *TranscriptFiles, conversationID, headID string, generation int64) (*seam.ContinuationSnapshot, error) {
	out := &seam.ContinuationSnapshot{}
	native, source, found, err := continuationNativeSession(ctx, files, conversationID, headID, generation)
	if err != nil {
		return nil, err
	}
	if found {
		out.Receipt, out.ThreadSource = native.continuationReceipt(conversationID), source
	}
	if out.ContextHandoff, err = readContextHandoffMark(ctx, files, conversationID, generation, source, found); err != nil {
		return nil, err
	}
	out.Pending = pendingProviderAttempts(seam.OpaqueID(conversationID))
	out.Recovery, err = readRecoveryGrant(ctx, conversationID)
	if err != nil {
		return out, err
	}
	out.NativeAbandon, err = readNativeAbandonContext(ctx, conversationID, headID, int(generation))
	return out, err
}

// readContextHandoffMark returns the chat's newest controlled handoff when it
// covers the head whose native line the next turn would continue from: that
// thread still holds the context the handoff replaced. A thread started after
// the handoff is newer than it and is continued as usual.
func readContextHandoffMark(ctx context.Context, files *TranscriptFiles, conversationID string, generation int64,
	source *seam.ContinuationThreadSource, threadFound bool) (*seam.ContextHandoffMark, error) {
	var fact contextHandoffFact
	found, err := files.ReadFact(ctx, conversationID, factContextHandoff, &fact)
	if err != nil || !found {
		return nil, err
	}
	threadGeneration := int(generation)
	if source != nil {
		threadGeneration = source.Generation
	}
	if threadFound && fact.CoveredGeneration < threadGeneration {
		return nil, nil
	}
	return &seam.ContextHandoffMark{CommandID: fact.CommandID, CheckpointID: fact.CheckpointID,
		CoveredHeadID: fact.CoveredHeadID, CoveredGeneration: fact.CoveredGeneration}, nil
}

// pendingProviderAttempts lists the conversation's pending attempts oldest first.
func pendingProviderAttempts(conversationID seam.OpaqueID) []seam.OpaqueID {
	live.mu.Lock()
	defer live.mu.Unlock()
	var pending []seam.OpaqueID
	for _, id := range live.attemptSeq {
		if a := live.attempts[id]; a.state == "pending" && a.attempt.Command.ConversationID == conversationID {
			pending = append(pending, id)
		}
	}
	return pending
}

// providerAttemptState reports the in-process state of an attempt.
func providerAttemptState(operationID seam.OpaqueID) (string, bool) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if a, ok := live.attempts[operationID]; ok {
		return a.state, true
	}
	return "", false
}

// transitionProviderAttempt moves a pending attempt to a terminal state and
// reports whether it was pending.
func transitionProviderAttempt(operationID seam.OpaqueID, to string) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	a, ok := live.attempts[operationID]
	if !ok || a.state != "pending" {
		return false
	}
	a.state = to
	return true
}

func (s *Store) BeginProviderAttempt(ctx context.Context, attempt seam.ProviderAttempt) error {
	head, err := readHead(ctx, string(attempt.Command.ConversationID))
	if err != nil {
		return err
	}
	if head.HeadID != string(attempt.Command.ConversationHeadID) || head.Generation != int64(attempt.Command.ExpectedConversationGeneration) {
		return &StaleGenerationError{Expected: int64(attempt.Command.ExpectedConversationGeneration), Current: head.Generation}
	}
	live.mu.Lock()
	var superseded []seam.OpaqueID
	for _, id := range live.attemptSeq {
		if a := live.attempts[id]; a.state == "pending" && string(a.attempt.Command.ConversationID) == head.ConversationID {
			a.state = "superseded"
			superseded = append(superseded, id)
		}
	}
	if _, exists := live.attempts[attempt.OperationID]; !exists {
		live.attemptSeq = append(live.attemptSeq, attempt.OperationID)
	}
	live.attempts[attempt.OperationID] = &liveAttempt{attempt: attempt, head: seam.OpaqueID(head.HeadID), state: "pending", created: time.Now().UTC()}
	live.mu.Unlock()
	s.recordRecoveryAttempt(attempt, seam.OpaqueID(head.HeadID))
	for _, operationID := range superseded {
		s.log.Info("conversation.provider_attempt.superseded", "module", "conversation", "operation_id", operationID, "superseded_by", attempt.OperationID)
	}
	s.log.Info("conversation.provider_attempt.begun", "module", "conversation", "operation_id", attempt.OperationID,
		"conversation_id", head.ConversationID, "head_id", head.HeadID, "generation", head.Generation)
	return nil
}

func (s *Store) ObserveProviderTurn(_ context.Context, operationID seam.OpaqueID, session seam.ProviderSession) error {
	live.mu.Lock()
	defer live.mu.Unlock()
	a, ok := live.attempts[operationID]
	if !ok || a.state != "pending" {
		return errors.New("provider attempt observation has no pending owner")
	}
	a.attempt.Session = session
	return nil
}
