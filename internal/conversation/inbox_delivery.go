package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pendingInbox lists the pending batch of one conversation. The goal source
// policy runs outside the state lock because it may call back into the store.
func (s *Store) pendingInbox(ctx context.Context, conversationID seam.OpaqueID, boundary bool) ([]seam.InboxItem, bool, error) {
	f := s.flight()
	f.mu.Lock()
	items := itemsOf(f.pendingOrdered(conversationID, boundary))
	f.mu.Unlock()
	if s.inboxSourcePolicy == nil {
		return items, false, nil
	}
	retained := make([]seam.InboxItem, 0, len(items))
	changed := false
	for _, item := range items {
		if item.Origin != "goal" || item.EditedBy != "" {
			retained = append(retained, item)
			continue
		}
		cause, policyErr := s.inboxSourcePolicy(ctx, item)
		if policyErr != nil {
			return nil, changed, policyErr
		}
		if cause == "" {
			retained = append(retained, item)
			continue
		}
		if len(cause) > 128 {
			return nil, changed, fmt.Errorf("conversation: inbox source policy cause exceeds its bound")
		}
		changed = s.cancelPendingInbox(item, cause) || changed
	}
	return retained, changed, nil
}

func (s *Store) cancelPendingInbox(item seam.InboxItem, cause string) bool {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[item.ItemID]
	if !ok || r.item.State != "pending" || r.item.Origin != "goal" || r.item.EditedBy != "" {
		return false
	}
	r.item.State, r.item.Cause, r.item.Revision = "cancelled", cause, r.item.Revision+1
	notifyInbox(r.item.ConversationID)
	s.finishInboxControl(r.item)
	s.log.Info("conversation.inbox.goal_policy_decision", "module", "conversation", "conversation_id", r.item.ConversationID,
		"item_id", r.item.ItemID, "state", r.item.State, "cause", cause, "revision", r.item.Revision)
	return true
}

// prepareInboxItemsLocked moves pending items to preparing; f.mu is held.
func (f *flightMemory) prepareInboxItemsLocked(items []seam.InboxItem, operationID seam.OpaqueID, boundary seam.InboxBoundary, sequence uint64) {
	for _, item := range items {
		r := f.inbox[item.ItemID]
		if r == nil || r.item.State != "pending" {
			continue
		}
		r.item.State, r.item.OperationID, r.item.Boundary, r.item.Sequence = "preparing", operationID, boundary, sequence
		r.item.Revision++
		notifyInbox(r.item.ConversationID)
	}
}

// PrepareInboxTurn drains the complete boundary batch and retains its exact
// working turn. No observed inventory or generation from a submitter
// participates in this host-owned delivery.
func (s *Store) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, revision uint64) (batch seam.InboxBatch, err error) {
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
	items, _, err := s.pendingInbox(ctx, target.Conversation.ConversationID, onlyOperator)
	if err != nil || len(items) == 0 {
		return batch, err
	}
	turn := seam.WorkingTurn{Sequence: revision + 1, Role: seam.WorkingTurnUser, SourceUsageAttemptID: target.UsageAttemptID}
	for _, item := range items {
		expanded := seam.InboxContent([]seam.InboxItem{item})
		start := len(turn.Content.Blocks) + len(expanded.Blocks) - len(item.Content.Blocks)
		turn.Content.Blocks = append(turn.Content.Blocks, expanded.Blocks...)
		turn.ControlLinks = append(turn.ControlLinks, seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxEditedBy: item.EditedBy, InboxProvenance: item.Provenance, Boundary: "tool_round", InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef, InboxChildResult: item.ChildResult, InboxTransport: item.Transport, InboxBlockStart: start, InboxBlockCount: len(item.Content.Blocks)})
	}
	if err = insertWorkingTurn(ctx, target.OperationID, turn); err != nil {
		return batch, err
	}
	f := s.flight()
	f.mu.Lock()
	f.prepareInboxItemsLocked(items, target.OperationID, "tool_round", turn.Sequence)
	f.mu.Unlock()
	for i := range items {
		items[i].State, items[i].OperationID, items[i].Boundary, items[i].Sequence = "preparing", target.OperationID, "tool_round", turn.Sequence
	}
	s.log.Info("conversation.inbox.prepared", "module", "conversation", "conversation_id", target.Conversation.ConversationID, "operation_id", target.OperationID, "boundary", "tool_round", "item_count", len(items), "sequence", turn.Sequence, "model_delivery", false)
	return seam.InboxBatch{Items: items, Turn: &turn, Revision: turn.Sequence}, nil
}

func (s *Store) PrepareInboxStart(ctx context.Context, conversationID seam.OpaqueID) ([]seam.InboxItem, error) {
	items, _, err := s.pendingInbox(ctx, conversationID, false)
	return items, err
}

func (s *Store) FinishInbox(ctx context.Context, ids []seam.OpaqueID, operationID seam.OpaqueID, state seam.InboxState, cause string) error {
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
	f.mu.Lock()
	r, ok := f.inbox[id]
	if !ok || !((r.item.State == "preparing" && r.item.OperationID == operationID) || (r.item.State == "pending" && operationID == "")) {
		f.mu.Unlock()
		return false, seam.InboxItem{}, nil
	}
	dropTurn := (state == "pending" || (state == "failed" && cause != "provider_handoff_unconfirmed")) && r.item.State == "preparing" && r.item.Boundary == "tool_round"
	sequence := r.item.Sequence
	f.mu.Unlock()
	if dropTurn {
		// No request was handed off. Remove only this unconsumed correction
		// row; completed provider/tool work before it remains immutable.
		if err := removeInboxWorkingTurn(ctx, operationID, sequence); err != nil {
			return false, seam.InboxItem{}, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.durable && state == "failed" {
		// A failed item stays visible until dismissed but is never replayed.
		if err := appendInboxSettled(r.item.ConversationID, r.item.ItemID, cause); err != nil {
			return false, seam.InboxItem{}, err
		}
	}
	r.item.State, r.item.OperationID, r.item.Cause, r.item.Revision = state, operationID, cause, r.item.Revision+1
	if state == "pending" {
		r.item.OperationID, r.item.Boundary, r.item.Sequence, r.attempt = "", "", 0, ""
	}
	notifyInbox(r.item.ConversationID)
	s.finishInboxControl(r.item)
	return true, r.item, nil
}
