package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// watchGoalChildHolds connects the goal runtime's holds to the inbox: a goal
// that is paused or out of budget holds the queued work woken in its
// children's conversations, and the goal letting it go starts it here.
func (a *Authority) watchGoalChildHolds() {
	holds, ok := a.goalExecutions.(seam.GoalChildConversationHolds)
	if !ok {
		return
	}
	a.goalChildHolds = holds
	holds.OnGoalChildConversationsReleased(a.releaseGoalChildWork)
}

// releaseGoalChildWork starts the queued work a goal held. A goal that can run
// again counts it as before; a goal that ended lets it run outside its budget,
// and the child conversation is told why when that work starts.
func (a *Authority) releaseGoalChildWork(release seam.GoalChildRelease) {
	a.log.Info("message: queued work released by its goal", "module", "message", "receipt", release.Ended, "goal_id", release.GoalID,
		"goal_state", release.State, "goal_ended", release.Ended, "goal_receipt_id", release.ReceiptID,
		"conversation_ids", release.Conversations, "conversation_count", len(release.Conversations))
	for _, conversation := range release.Conversations {
		a.forgetGoalHeld(conversation, "")
		if release.Ended {
			a.mu.Lock()
			if a.goalReleased == nil {
				a.goalReleased = map[seam.OpaqueID]seam.GoalChildRelease{}
			}
			a.goalReleased[conversation] = release
			a.mu.Unlock()
		}
		a.scheduleInbox(conversation)
	}
}

// goalChildInboxScope narrows a batch about to start in a goal's child
// conversation. While the goal holds the conversation's woken work, only what
// the person typed there starts; everything else stays queued, unclaimed, and
// the conversation says why in plain words. The held work starts when the goal
// lets it go.
func (a *Authority) goalChildInboxScope(ctx context.Context, coord seam.AttachmentCoordinate, items []seam.InboxItem) ([]seam.InboxItem, seam.InboxScope) {
	woken := wokenInboxItems(items)
	if a.goalChildHolds == nil || len(woken) == 0 {
		return items, seam.InboxScopeAll
	}
	goalID, state, held, err := a.goalChildHolds.HoldGoalChildConversation(ctx, coord.ConversationID)
	if err != nil {
		a.log.Warn("message: goal hold check failed", "module", "message", "conversation_id", coord.ConversationID,
			"item_count", len(items), "cause_type", typedCauseType(err), "cause", err.Error(),
			"effect", "the queued work starts without checking whether the goal that started it can run")
		return items, seam.InboxScopeAll
	}
	if !held {
		a.showGoalReleased(ctx, coord, woken)
		return items, seam.InboxScopeAll
	}
	a.showGoalHeld(ctx, coord, goalID, state, woken)
	return seam.InboxScopeDirectOperator.InScope(items), seam.InboxScopeDirectOperator
}

// goalChildToolRoundScope is which pending items a running turn's tool round
// takes: only what the person typed while a goal holds the conversation's
// woken work, which then waits for the goal.
func (a *Authority) goalChildToolRoundScope(ctx context.Context, job *dispatchJob) seam.InboxScope {
	if a.goalChildHolds == nil || job == nil || job.op == nil {
		return seam.InboxScopeAll
	}
	goalID, state, held, err := a.goalChildHolds.HoldGoalChildConversation(ctx, job.op.conversationID)
	if err != nil {
		a.logWith(job.op.operationID, job.op.traceID).Warn("message: goal hold check failed", "conversation_id", job.op.conversationID,
			"boundary", "tool_round", "cause_type", typedCauseType(err), "cause", err.Error(),
			"effect", "this tool round takes queued work without checking whether the goal that started it can run")
		return seam.InboxScopeAll
	}
	if !held {
		return seam.InboxScopeAll
	}
	a.logWith(job.op.operationID, job.op.traceID).Debug("message: tool round takes only the person's input; the goal holds queued work",
		"conversation_id", job.op.conversationID, "goal_id", goalID, "goal_state", state)
	return seam.InboxScopeDirectOperator
}

// showGoalHeld tells the child conversation once why its queued work waits.
func (a *Authority) showGoalHeld(ctx context.Context, coord seam.AttachmentCoordinate, goalID seam.OpaqueID, state seam.GoalState, woken []seam.InboxItem) {
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "goal_id", goalID,
		"goal_state", state, "item_count", len(woken), "item_id", woken[0].ItemID, "receipt", true)
	eventID := seam.OpaqueID(string(woken[0].ItemID) + ".goal-held." + string(state))
	if !a.noteGoalHeld(coord.ConversationID, eventID) {
		// The same hold was already shown; more queued work only waits with it.
		log.Debug("message: queued work still held until its goal can run")
		return
	}
	notice := seam.ConversationNotice{Code: string(seam.CodeGoalNotActive), Message: seam.GoalChildHeldMessage(state), AnchorOperationID: woken[0].ItemID}
	recorded, why, err := a.recordGoalNotice(ctx, coord, notice, eventID)
	if why != "" {
		a.forgetGoalHeld(coord.ConversationID, eventID)
		log.Warn("message: queued work held until its goal can run", "notice", "not_shown", "notice_reason", why, "notice_cause", err,
			"effect", "the work stays queued and the chat could not be told why")
		return
	}
	log.Info("message: queued work held until its goal can run", "notice", "shown", "notice_id", recorded.NoticeID,
		"effect", "the work stays queued and starts when the goal can run again")
}

// showGoalReleased tells the child conversation, as the held work an ended
// goal let go starts, that it runs outside that goal's budget.
func (a *Authority) showGoalReleased(ctx context.Context, coord seam.AttachmentCoordinate, woken []seam.InboxItem) {
	a.mu.Lock()
	release, ok := a.goalReleased[coord.ConversationID]
	delete(a.goalReleased, coord.ConversationID)
	a.mu.Unlock()
	if !ok {
		return
	}
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "goal_id", release.GoalID, "goal_state", release.State,
		"goal_receipt_id", release.ReceiptID, "item_count", len(woken), "item_id", woken[0].ItemID, "receipt", true)
	eventID := seam.OpaqueID(string(release.ReceiptID) + ".goal-released." + string(coord.ConversationID))
	notice := seam.ConversationNotice{Code: string(seam.CodeGoalNotActive), Message: seam.GoalChildReleasedMessage(release.State), AnchorOperationID: woken[0].ItemID}
	recorded, why, err := a.recordGoalNotice(ctx, coord, notice, eventID)
	if why != "" {
		log.Warn("message: held work starts after its goal ended", "notice", "not_shown", "notice_reason", why, "notice_cause", err,
			"effect", "the work runs outside the ended goal's budget and the chat could not be told why")
		return
	}
	log.Info("message: held work starts after its goal ended", "notice", "shown", "notice_id", recorded.NoticeID,
		"effect", "the work runs outside the ended goal's budget")
}

// recordGoalNotice records a goal hold or release notice. why is empty when it
// was shown, else the reason it was not, with err its cause.
func (a *Authority) recordGoalNotice(ctx context.Context, coord seam.AttachmentCoordinate, notice seam.ConversationNotice, eventID seam.OpaqueID) (seam.ConversationNotice, string, error) {
	store, ok := a.store.(seam.ConversationNoticeStore)
	if !ok {
		return notice, "notice_store_unavailable", nil
	}
	noticeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	recorded, err := store.RecordConversationNotice(noticeCtx, coord, notice, eventID)
	if err != nil {
		return notice, "notice_record_failed", err
	}
	return recorded, "", nil
}

// wokenInboxItems is the batch's items the person did not type there.
func wokenInboxItems(items []seam.InboxItem) []seam.InboxItem {
	var out []seam.InboxItem
	for _, item := range items {
		if !item.IsDirectOperatorInput() {
			out = append(out, item)
		}
	}
	return out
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
