package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	store, ok := a.store.(seam.InboxStore)
	if !ok {
		return seam.InboxItem{}, errors.New("conversation inbox is unavailable")
	}
	if hasProviderParts(cmd.Content, 0) {
		return seam.InboxItem{}, errors.New("provider continuation state is not operator input")
	}
	resolved, _, resolveErr := a.resolveContextInbox(ctx, cmd.AttachmentCoordinate)
	if resolveErr != nil {
		return seam.InboxItem{}, resolveErr
	}
	cmd.AttachmentCoordinate = resolved
	if cmd.RouteModel == nil {
		a.mu.Lock()
		for _, op := range a.inFlight {
			if op.conversationID == cmd.ConversationID {
				binding := op.binding
				cmd.FallbackBinding = &binding
				if op.routeModel != nil {
					choice := op.routeModel.RouteModelIntent
					cmd.RouteModel = &choice
				}
				break
			}
		}
		a.mu.Unlock()
	}
	if cmd.Mode == "interrupt" {
		cmd.InterruptOperationID = a.conversationOperation(cmd.ConversationID)
	}
	item, err := store.SubmitInbox(ctx, cmd)
	seen := map[seam.OpaqueID]bool{cmd.ConversationID: true}
	for errors.Is(err, seam.ErrInboxSuccessorChanged) {
		resolved, _, resolveErr := a.resolveContextInbox(ctx, cmd.AttachmentCoordinate)
		if resolveErr != nil {
			return seam.InboxItem{}, resolveErr
		}
		if seen[resolved.ConversationID] || len(seen) >= 128 {
			return seam.InboxItem{}, err
		}
		seen[resolved.ConversationID] = true
		cmd.AttachmentCoordinate = resolved
		item, err = store.SubmitInbox(ctx, cmd)
	}
	if err != nil {
		return item, err
	}
	a.rememberInboxOwner(cmd.AttachmentCoordinate)
	if item.InterruptOperationID != "" {
		_, err = a.Cancel(ctx, item.InterruptOperationID)
		a.log.Info("message: inbox interrupt addressed", "module", "message", "conversation_id", cmd.ConversationID, "item_id", item.ItemID, "operation_id", item.InterruptOperationID)
	}
	if err == nil && a.steerSubmittedInbox(ctx, item) {
		item.State = seam.InboxStateDelivered
		return item, nil
	}
	a.scheduleInbox(cmd.ConversationID)
	return item, err
}

func (a *Authority) rememberInboxOwner(coord seam.AttachmentCoordinate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inboxOwners == nil {
		a.inboxOwners = map[seam.OpaqueID]seam.AttachmentCoordinate{}
	}
	a.inboxOwners[coord.ConversationID] = coord
}

// StopConversation keeps plain Stop distinct from Send-now. Only Send-now
// commits the pending batch's target before cancelling that exact operation.
func (a *Authority) StopConversation(ctx context.Context, coord seam.AttachmentCoordinate, intent seam.InboxStopIntent) (seam.CancelOutcome, error) {
	outcome, _, _, err := a.StopConversationDecided(ctx, coord, intent)
	return outcome, err
}

// StopConversationDecided is StopConversation that also reports what it
// decided about: the operation it found running in the conversation (empty
// when nothing ran, which is the not_found answer) and the intent it applied.
// The bridge logs that with its lane and queue wait on every stop press.
func (a *Authority) StopConversationDecided(ctx context.Context, coord seam.AttachmentCoordinate, intent seam.InboxStopIntent) (seam.CancelOutcome, seam.OpaqueID, seam.InboxStopIntent, error) {
	id := coord.ConversationID
	target := a.conversationOperation(id)
	if intent == "" {
		intent = seam.InboxStopIntentStop
	}
	if target == "" {
		return seam.CancelNotFound, "", intent, nil
	}
	outcome, err := a.stopTarget(ctx, coord, target, intent)
	return outcome, target, intent, err
}

func (a *Authority) stopTarget(ctx context.Context, coord seam.AttachmentCoordinate, target seam.OpaqueID, intent seam.InboxStopIntent) (seam.CancelOutcome, error) {
	id := coord.ConversationID
	if intent == seam.InboxStopIntentStop {
		return a.Cancel(ctx, target)
	}
	if intent != seam.InboxStopIntentInterrupt {
		return seam.CancelNotFound, errors.New("unsupported conversation stop intent")
	}
	store, ok := a.store.(seam.InboxInterruptStore)
	if !ok {
		captureErr := errors.New("durable inbox interrupt intent is unavailable")
		a.log.Error("message: inbox interrupt intent capture failed", "module", "message", "conversation_id", id, "operation_id", target, "cause", captureErr.Error())
		outcome, cancelErr := a.Cancel(ctx, target)
		return outcome, errors.Join(captureErr, cancelErr)
	}
	capture, captureErr := store.CapturePendingInboxInterrupt(ctx, coord, target)
	if captureErr == nil && len(capture.MatchedItemIDs) == 0 {
		a.log.Info("message: inbox interrupt has no matching pending items", "module", "message",
			"conversation_id", id, "target_operation_id", target,
			"pending_item_count", len(capture.PendingItemIDs), "skipped_prior_intent", capture.SkippedPriorIntent)
		return seam.CancelNotFound, nil
	}
	if captureErr == nil {
		a.log.Info("message: inbox interrupt intent captured", "module", "message",
			"conversation_id", id, "target_operation_id", target,
			"matched_item_count", len(capture.MatchedItemIDs), "pending_item_count", len(capture.PendingItemIDs),
			"skipped_prior_intent", capture.SkippedPriorIntent)
	} else {
		a.log.Error("message: inbox interrupt intent capture failed", "module", "message",
			"conversation_id", id, "target_operation_id", target, "cause", captureErr.Error())
	}
	a.log.Info("message: inbox interrupt requested", "module", "message", "conversation_id", id, "operation_id", target)
	outcome, cancelErr := a.Cancel(ctx, target)
	return outcome, errors.Join(captureErr, cancelErr)
}
func inboxIDs(items []seam.InboxItem) []seam.OpaqueID {
	ids := make([]seam.OpaqueID, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ItemID)
	}
	return ids
}

// Capture before inbox admission: a terminal callback may start the replacement
// as soon as its item commits. Interruption must never cancel that successor.
func (a *Authority) conversationOperation(id seam.OpaqueID) seam.OpaqueID {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, op := range a.inFlight {
		if op.conversationID == id && !op.terminal {
			return op.operationID
		}
	}
	return ""
}
