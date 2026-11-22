package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepareInboxItemsLocked moves pending items to preparing; f.mu is held.
func (f *flightMemory) prepareInboxItemsLocked(ctx context.Context, items []seam.InboxItem, operationID seam.OpaqueID, boundary seam.InboxBoundary, sequence uint64) {
	for _, item := range items {
		r := f.inbox[item.ItemID]
		if r == nil || r.item.State != "pending" {
			continue
		}
		r.item.State, r.item.OperationID, r.item.Boundary, r.item.Sequence = "preparing", operationID, boundary, sequence
		r.item.Revision++
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(r.item.ConversationID), 0)
	}
}

// PrepareInboxTurn drains the complete boundary batch and retains its exact
// working turn. No observed inventory or generation from a submitter
// participates in this host-owned delivery.
func (s *Store) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, revision uint64) (batch seam.InboxBatch, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	// A top-level prime takes only the operator's input and child results at a
	// tool boundary; goal, job and other wakes wait for their own turn.
	onlyOperator := target.Conversation.StandingAgentID == seam.StandingAgentID
	if onlyOperator {
		child, e := childConversation(ctx, target.Conversation.ConversationID)
		if e != nil {
			return batch, e
		}
		if child {
			onlyOperator = false
		}
	}
	// Source policy runs unlocked. Requalify its exact snapshot before owning
	// the batch; if it raced an edit, gather again instead of failing the turn.
	f := s.flight()
	var items []seam.InboxItem
	for {
		if err = ctx.Err(); err != nil {
			return batch, err
		}
		items, _, err = s.pendingInbox(ctx, target.Conversation.ConversationID, onlyOperator)
		if err != nil || len(items) == 0 {
			return batch, err
		}
		f.mu.Lock()
		if f.rolloverFences[target.Conversation.ConversationID] != "" {
			f.mu.Unlock()
			return batch, inboxClaimRecoveryPending()
		}
		if err = f.checkInboxRehome(target.Conversation.ConversationID); err != nil {
			f.mu.Unlock()
			return batch, err
		}
		if sameJSON(itemsOf(f.pendingOrdered(target.Conversation.ConversationID, onlyOperator)), items) {
			break
		}
		f.mu.Unlock()
	}
	defer f.mu.Unlock()
	turn := seam.WorkingTurn{Sequence: revision + 1, Role: seam.WorkingTurnUser, SourceUsageAttemptID: target.UsageAttemptID}
	if digest, ok := seam.ChildResultDigest(items); ok {
		// The same digest seam.InboxContent opens a next-turn batch with.
		turn.Content.Blocks = append(turn.Content.Blocks, digest)
	}
	for _, item := range items {
		expanded := seam.InboxContent([]seam.InboxItem{item})
		start := len(turn.Content.Blocks) + len(expanded.Blocks) - len(item.Content.Blocks)
		turn.Content.Blocks = append(turn.Content.Blocks, expanded.Blocks...)
		turn.ControlLinks = append(turn.ControlLinks, seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxEditedBy: item.EditedBy, InboxProvenance: item.Provenance, Boundary: "tool_round", InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef, InboxChildResult: item.ChildResult, InboxTransport: item.Transport, InboxBlockStart: start, InboxBlockCount: len(item.Content.Blocks)})
	}
	claim, err := s.beginInboxClaimLocked(ctx, f, items, target.OperationID, "tool_round", turn.Sequence)
	if err != nil {
		return batch, err
	}
	if err = insertWorkingTurn(ctx, target.OperationID, turn); err != nil {
		if recoveryErr := s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, claim); recoveryErr != nil {
			return batch, errors.Join(inboxClaimRecoveryPending(), err, recoveryErr)
		}
		return batch, err
	}
	// Insertion is in-memory and atomic. Keeping the inbox lock through it
	// leaves the batch pending on failure, with no partial claim to unwind.
	f.prepareInboxItemsLocked(ctx, items, target.OperationID, "tool_round", turn.Sequence)
	s.finishInboxClaimLocked(ctx, f, claim)
	for i := range items {
		items[i] = f.inbox[items[i].ItemID].item
	}
	s.log.Info("conversation.inbox.prepared", "module", "conversation", "conversation_id", target.Conversation.ConversationID, "operation_id", target.OperationID, "boundary", "tool_round", "item_count", len(items), "sequence", turn.Sequence, "model_delivery", false)
	return seam.InboxBatch{Items: items, Turn: &turn, Revision: turn.Sequence}, nil
}

func (s *Store) PrepareInboxStart(ctx context.Context, conversationID seam.OpaqueID) ([]seam.InboxItem, error) {
	items, _, err := s.pendingInbox(ctx, conversationID, false)
	return items, err
}

func (s *Store) FinishInbox(ctx context.Context, ids []seam.OpaqueID, operationID seam.OpaqueID, state seam.InboxState, cause string) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if len(ids) == 0 {
		return nil
	}
	f := s.flight()
	for _, id := range ids {
		finished, appended, err := s.finishOneInbox(ctx, f, id, operationID, state, cause)
		if err != nil {
			return err
		}
		if !finished {
			continue
		}
		if operationID != "" {
			raw, marshalErr := json.Marshal(seam.InboxChangedEvent{Item: appended})
			if marshalErr != nil {
				return marshalErr
			}
			// The frame shares the owning operation and is replayed by the
			// normal journal. Item identity, not text, identifies the inline input.
			if _, err = appendCanonicalFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: seam.NewOpaqueID(), ConversationID: appended.ConversationID},
				OperationID: operationID, SchemaVersion: seam.InboxChangedSchema, EventKey: "inbox:" + string(id) + ":" + string(state),
				Payload: raw, CreatedAt: time.Now().UTC()}, nil); err != nil {
				return err
			}
		}
		s.log.Info("conversation.inbox.delivery", "module", "conversation", "item_id", id, "operation_id", operationID, "state", state, "cause", cause)
	}
	return nil
}

func (s *Store) finishOneInbox(ctx context.Context, f *flightMemory, id, operationID seam.OpaqueID, state seam.InboxState, cause string) (bool, seam.InboxItem, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	var r *inboxRecord
	var dispatchedAt *time.Time
	for {
		f.mu.Lock()
		var ok bool
		r, ok = f.inbox[id]
		if !ok || !((r.item.State == "preparing" && r.item.OperationID == operationID) || (r.item.State == "pending" && operationID == "")) {
			f.mu.Unlock()
			return false, seam.InboxItem{}, nil
		}
		if r.rehome != nil {
			status := inboxRehomeStatus(r.rehome)
			f.mu.Unlock()
			return false, seam.InboxItem{}, status
		}
		if r.claim != nil {
			status := inboxClaimStatus(r.claim)
			f.mu.Unlock()
			return false, seam.InboxItem{}, status
		}
		control := f.live[id]
		if !controlNeedsUsageTime(r, control, state) {
			break
		}
		snapshot, snapshotErr := controlUsageSnapshot(r, control)
		attempt := r.attempt
		f.mu.Unlock()
		if snapshotErr != nil {
			return false, seam.InboxItem{}, snapshotErr
		}
		// This host-owned usage source can reenter inbox and control methods.
		// As before, missing usage is a timestamp fallback, not a refusal.
		_, view, usageErr := readTargetUsage(context.WithoutCancel(ctx), attempt, operationID)
		f.mu.Lock()
		current, currentControl := f.inbox[id], f.live[id]
		if current != r || currentControl != control {
			f.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return false, seam.InboxItem{}, err
			}
			continue
		}
		if current.rehome != nil {
			status := inboxRehomeStatus(current.rehome)
			f.mu.Unlock()
			return false, seam.InboxItem{}, status
		}
		if current.claim != nil {
			status := inboxClaimStatus(current.claim)
			f.mu.Unlock()
			return false, seam.InboxItem{}, status
		}
		currentSnapshot, snapshotErr := controlUsageSnapshot(current, currentControl)
		if snapshotErr != nil {
			f.mu.Unlock()
			return false, seam.InboxItem{}, snapshotErr
		}
		if !bytes.Equal(snapshot, currentSnapshot) {
			f.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return false, seam.InboxItem{}, err
			}
			continue
		}
		if usageErr == nil && view.DispatchedAt != nil {
			at := *view.DispatchedAt
			dispatchedAt = &at
		}
		break
	}
	defer f.mu.Unlock()
	dropTurn := (state == "pending" || (state == "failed" && !inboxDeliveryUncertain(cause))) && r.item.State == "preparing" && r.item.Boundary == "tool_round"
	sequence := r.item.Sequence
	if dropTurn {
		// No request was handed off. Remove only this unconsumed correction
		// row; completed provider/tool work before it remains immutable.
		if err := removeInboxWorkingTurn(ctx, operationID, sequence); err != nil {
			return false, seam.InboxItem{}, err
		}
	}
	if r.durable && state == "failed" {
		// A failed item stays visible until dismissed but is never replayed.
		files, err := settledFiles(s.transcriptFiles)
		if err != nil {
			return false, seam.InboxItem{}, err
		}
		if err := appendInboxSettledContext(ctx, files, r.item.ConversationID, r.item.ItemID, cause); err != nil {
			return false, seam.InboxItem{}, err
		}
	}
	if state == "failed" || state == "cancelled" || state == "removed" {
		if err := s.supersedeGoalWake(ctx, r.item); err != nil {
			return false, seam.InboxItem{}, err
		}
		if err := s.supersedeJobWake(ctx, r.item); err != nil {
			return false, seam.InboxItem{}, err
		}
	}
	r.item.State, r.item.OperationID, r.item.Cause, r.item.Revision = state, operationID, cause, r.item.Revision+1
	if state == "pending" {
		r.item.OperationID, r.item.Boundary, r.item.Sequence, r.attempt = "", "", 0, ""
	}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(r.item.ConversationID), 0)
	s.finishInboxControl(r.item, dispatchedAt)
	return true, r.item, nil
}
