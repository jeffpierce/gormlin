package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readContinuation assembles what the next native turn needs: the completed
// receipt at the head (from the transcript), the process's pending provider
// attempts, any recovery grant and any native abandonment of this head.
func readContinuation(ctx context.Context, _ *ledger.ReadTx, conversationID, headID string) (*seam.ContinuationSnapshot, error) {
	out := &seam.ContinuationSnapshot{}
	current, count, err := completedHeadReceiptAt(ctx, conversationID, headID)
	if err != nil {
		return nil, err
	}
	if count > 1 {
		setLegacyInstructionError(out, "native legacy attribution: current committed head has ambiguous completed receipts")
	} else if count == 1 {
		var receipt seam.Receipt
		if err := json.Unmarshal([]byte(current.raw), &receipt); err != nil {
			setLegacyInstructionError(out, "native legacy attribution: current receipt is not valid JSON")
		} else {
			out.Receipt = &receipt
			if err := readNativeLegacyDefinitions(ctx, nil, conversationID, current, receipt, out); err != nil {
				return nil, err
			}
		}
	}
	out.Pending = pendingProviderAttempts(seam.OpaqueID(conversationID))
	out.Recovery, err = readRecoveryGrant(ctx, nil, conversationID)
	if err != nil {
		return out, err
	}
	out.NativeAbandon, err = readNativeAbandonContext(ctx, nil, conversationID, headID, int(current.generation))
	return out, err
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
	head, err := readHead(ctx, nil, string(attempt.Command.ConversationID))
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
