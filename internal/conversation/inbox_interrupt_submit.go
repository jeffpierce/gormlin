package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishInterruptSubmission queues a Send-now message without holding
// flight.mu across the durable append. It is called under flight.mu and
// returns under flight.mu (the caller's deferred unlock stays balanced).
//
// Order: the item is recorded in f.appending (memory only; the pending list
// shows it to a goal runtime that is settling the cancelled turn), flight.mu is
// released, the queue line is appended to the inbox queue log, then onQueued
// runs (it cancels the running turn) and the item becomes a claimable inbox
// record. A line that did not save refuses the message (writeInboxQueueLine)
// and onQueued is not called. On the non-exact route the message's grace
// timer (interruptCancelGrace, internal/message) cancels the turn when this
// write takes longer, even before it returns: a write that then fails leaves
// the turn cancelled and the message refused to its sender. An exact Send now
// that already wrote its whole line and cancelled the turn (pending.queued,
// signalReservedInterrupt) writes no second line: that one holds the message.
func (s *Store) finishInterruptSubmission(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt, onQueued func()) (seam.InboxItem, error) {
	item := pending.item
	if f.appending == nil {
		f.appending = make(map[seam.OpaqueID]seam.InboxItem)
	}
	f.appending[item.ItemID] = item
	f.mu.Unlock()
	relocked := false
	defer func() {
		if !relocked { // a panic below: the caller's deferred unlock needs the lock held
			f.mu.Lock()
			delete(f.appending, item.ItemID)
		}
	}()
	appendStarted := time.Now()
	var err error
	route := "send_now_exact"
	if !pending.queued {
		route = "send_now"
		err = s.writeInboxQueueLine(item, submissionReplay(pending), route)
	}
	appendMS := time.Since(appendStarted).Milliseconds()
	if err == nil && onQueued != nil {
		onQueued()
	}
	f.mu.Lock()
	relocked = true
	delete(f.appending, item.ItemID)
	if err != nil {
		return seam.InboxItem{}, err
	}
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: true, replay: submissionReplay(pending)}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "origin", "operator",
		"state", "pending", "mode", pending.mode, "arrival_sequence", item.ArrivalSequence, "route", route, "append_ms", appendMS)
	return item, nil
}

// appendingInterruptItems lists the Send-now items of one conversation that are
// recorded in memory but not yet claimable inbox records: their queue line is
// being written, or is already written (an exact Send now writes it before it
// cancels the turn, signalReservedInterrupt). f.mu must be held.
func (f *flightMemory) appendingInterruptItems(conversation seam.OpaqueID) []seam.InboxItem {
	var out []seam.InboxItem
	for _, item := range f.appending {
		if item.ConversationID == conversation && item.InterruptOperationID != "" {
			out = append(out, item)
		}
	}
	return out
}
