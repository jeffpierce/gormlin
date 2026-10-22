package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BindInboxAttempt(ctx context.Context, ids []seam.OpaqueID, operationID, attemptID seam.OpaqueID) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err = tx.Exec(ctx, "UPDATE conversation_inbox SET delivery_attempt_id=? WHERE item_id=? AND operation_id=? AND state='preparing'", attemptID, id, operationID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Reconcile only delivery owners absent from this host. Existing orphan-owner
// observation decides whether another process is still running. A possible
// provider handoff is never silently replayed after restart.
func (s *Store) RecoverInbox(ctx context.Context, conversationID seam.OpaqueID, live []seam.OpaqueID) error {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT item_id,operation_id,delivery_attempt_id,cause FROM conversation_inbox WHERE conversation_id=? AND state='preparing'", conversationID)
	if err != nil {
		tx.Close()
		return err
	}
	type reservation struct {
		id, operation, attempt seam.OpaqueID
		cause                  string
	}
	var pending []reservation
	for rows.Next() {
		var r reservation
		if err = rows.Scan(&r.id, &r.operation, &r.attempt, &r.cause); err != nil {
			rows.Close()
			tx.Close()
			return err
		}
		pending = append(pending, r)
	}
	err = rows.Err()
	rows.Close()
	tx.Close()
	if err != nil {
		return err
	}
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
		writer, err := s.ledger.BeginWrite(ctx)
		if err != nil {
			return err
		}
		attempt := r.attempt
		if r.cause == "legacy_wake_owner_unsettled" {
			// The old wake owner did not know this adopted item's ID; look
			// across its exact operation for a later observed handoff.
			attempt = ""
		}
		handoff, err := dispatchHandoffTx(ctx, writer, r.operation, attempt)
		writer.Rollback()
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
