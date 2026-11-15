package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BindInboxAttempt(_ context.Context, ids []seam.OpaqueID, operationID, attemptID seam.OpaqueID) error {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		if r := f.inbox[id]; r != nil && r.start != nil {
			return inboxStartPending()
		}
		if r := f.inbox[id]; r != nil && r.claim != nil {
			return inboxClaimStatus(r.claim)
		}
	}
	for _, id := range ids {
		if r := f.inbox[id]; r != nil && r.item.OperationID == operationID && r.item.State == "preparing" {
			r.attempt = attemptID
		}
	}
	return nil
}

// Reconcile only delivery owners absent from this host. Existing orphan-owner
// observation decides whether another process is still running. A possible
// provider handoff is never silently replayed.
func (s *Store) RecoverInbox(ctx context.Context, conversationID seam.OpaqueID, live []seam.OpaqueID) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	type reservation struct {
		id, operation, attempt seam.OpaqueID
		cause                  string
	}
	f := s.flight()
	f.mu.Lock()
	if f.inboxStartHolds[conversationID] != nil {
		f.mu.Unlock()
		return inboxStartPending()
	}
	if err := s.recoverInboxClaimsLocked(ctx, f, conversationID); err != nil {
		f.mu.Unlock()
		return err
	}
	var pending []reservation
	for _, r := range f.inbox {
		if r.item.ConversationID == conversationID && r.item.State == "preparing" {
			pending = append(pending, reservation{r.item.ItemID, r.item.OperationID, r.attempt, r.item.Cause})
		}
	}
	f.mu.Unlock()
	for _, r := range pending {
		owned := false
		for _, id := range live {
			if id == r.operation {
				owned = true
				break
			}
		}
		if owned {
			continue
		}
		if r.operation != "" {
			settled, err := s.healActiveDispatch(ctx, string(r.operation))
			if err != nil {
				return err
			}
			if !settled {
				continue
			}
		}
		// Current and adopted input share the same handoff evidence. In
		// particular, native compaction can have been issued before a normal
		// usage attempt was created or bound to this item.
		handoff, err := readDispatchHandoff(ctx, r.operation, r.attempt)
		if err != nil {
			return err
		}
		if handoff.state == "preparing" {
			continue
		}
		if handoff.attempt != "" {
			if err = s.BindInboxAttempt(ctx, []seam.OpaqueID{r.id}, r.operation, handoff.attempt); err != nil {
				return err
			}
		}
		if err = s.FinishInbox(ctx, []seam.OpaqueID{r.id}, r.operation, handoff.state, handoff.cause); err != nil {
			return err
		}
		s.log.Info("conversation.inbox.recovered", "module", "conversation", "receipt", true,
			"conversation_id", conversationID, "item_id", r.id, "operation_id", r.operation,
			"delivery_attempt_id", handoff.attempt, "state", handoff.state, "cause", handoff.cause,
			"possible_effect", handoff.possibleEffect, "native_compaction_state", handoff.compactionState,
			"provider_attempt_state", handoff.providerAttemptState)
	}
	return nil
}
