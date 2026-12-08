package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// watchGoalChildHolds connects the goal runtime's holds to the inbox: a goal
// that is paused or out of budget holds the queued work woken in its
// children's conversations, and the goal starting again releases it here.
func (a *Authority) watchGoalChildHolds() {
	holds, ok := a.goalExecutions.(seam.GoalChildConversationHolds)
	if !ok {
		return
	}
	a.goalChildHolds = holds
	holds.OnGoalChildConversationsReleased(func(goalID seam.OpaqueID, conversations []seam.OpaqueID) {
		a.log.Info("message: queued work released by its goal", "module", "message", "goal_id", goalID,
			"conversation_ids", conversations, "conversation_count", len(conversations))
		for _, conversation := range conversations {
			a.forgetGoalHeld(conversation, "")
			a.scheduleInbox(conversation)
		}
	})
}

// holdGoalChildInbox reports whether a woken batch in a goal's child
// conversation waits for that goal. Held items stay queued, unclaimed, with a
// plain-words notice on the child conversation; they start when the goal is
// resumed or has budget again. The person's own messages are never held.
func (a *Authority) holdGoalChildInbox(ctx context.Context, coord seam.AttachmentCoordinate, items []seam.InboxItem) bool {
	if a.goalChildHolds == nil || len(items) == 0 || inboxBatchHasAnyOperator(items) {
		return false
	}
	goalID, state, held, err := a.goalChildHolds.HoldGoalChildConversation(ctx, coord.ConversationID)
	if err != nil {
		a.log.Warn("message: goal hold check failed", "module", "message", "conversation_id", coord.ConversationID,
			"item_count", len(items), "cause_type", typedCauseType(err), "cause", err.Error(),
			"effect", "the queued work starts without checking whether the goal that started it can run")
		return false
	}
	if !held {
		return false
	}
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "goal_id", goalID,
		"goal_state", state, "item_count", len(items), "item_id", items[0].ItemID, "receipt", true)
	eventID := seam.OpaqueID(string(items[0].ItemID) + ".goal-held." + string(state))
	if !a.noteGoalHeld(coord.ConversationID, eventID) {
		// The same hold was already shown; more queued work only waits with it.
		log.Debug("message: queued work still held until its goal can run")
		return true
	}
	notice := seam.ConversationNotice{Code: string(seam.CodeGoalNotActive), Message: seam.GoalChildHeldMessage(state), AnchorOperationID: items[0].ItemID}
	store, ok := a.store.(seam.ConversationNoticeStore)
	if !ok {
		log.Warn("message: queued work held until its goal can run", "notice", "not_shown", "notice_reason", "notice_store_unavailable",
			"effect", "the work stays queued and the chat could not be told why")
		return true
	}
	noticeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	recorded, recordErr := store.RecordConversationNotice(noticeCtx, coord, notice, eventID)
	if recordErr != nil {
		a.forgetGoalHeld(coord.ConversationID, eventID)
		log.Warn("message: queued work held until its goal can run", "notice", "not_shown", "notice_reason", "notice_record_failed",
			"notice_cause", recordErr, "effect", "the work stays queued and the chat could not be told why")
		return true
	}
	log.Info("message: queued work held until its goal can run", "notice", "shown", "notice_id", recorded.NoticeID,
		"effect", "the work stays queued and starts when the goal can run again")
	return true
}

func inboxBatchHasAnyOperator(items []seam.InboxItem) bool {
	for _, item := range items {
		if item.Origin == seam.InboxOriginOperator {
			return true
		}
	}
	return false
}

// noteGoalHeld reports whether this hold is new for the conversation, so one
// hold is shown and logged once however many wakes queue behind it.
func (a *Authority) noteGoalHeld(conversation, eventID seam.OpaqueID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.goalHeldShown[conversation] == eventID {
		return false
	}
	if a.goalHeldShown == nil {
		a.goalHeldShown = map[seam.OpaqueID]seam.OpaqueID{}
	}
	a.goalHeldShown[conversation] = eventID
	return true
}

// forgetGoalHeld clears a shown hold: any hold when eventID is empty, else only that one.
func (a *Authority) forgetGoalHeld(conversation, eventID seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if eventID == "" || a.goalHeldShown[conversation] == eventID {
		delete(a.goalHeldShown, conversation)
	}
}
