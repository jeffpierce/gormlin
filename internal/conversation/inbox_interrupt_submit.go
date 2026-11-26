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
// released, onQueued runs (it cancels the running turn), then the queue line is
// appended to the transcript. The item becomes a claimable inbox record once
// that write returns, whether or not it saved: the message is queued from this
// process's memory and a failed write is logged (writeInboxQueueLine).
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
	if onQueued != nil {
		onQueued()
	}
	appendStarted := time.Now()
	durable := s.writeInboxQueueLine(ctx, item, submissionReplay(pending), "send_now")
	appendMS := time.Since(appendStarted).Milliseconds()
	f.mu.Lock()
	relocked = true
	delete(f.appending, item.ItemID)
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: durable, replay: submissionReplay(pending)}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "origin", "operator",
		"state", "pending", "mode", pending.mode, "arrival_sequence", item.ArrivalSequence, "route", "send_now", "append_ms", appendMS)
	return item, nil
}

// appendingInterruptItems lists the Send-now items of one conversation that are
// recorded in memory and not yet on disk. f.mu must be held.
func (f *flightMemory) appendingInterruptItems(conversation seam.OpaqueID) []seam.InboxItem {
	var out []seam.InboxItem
	for _, item := range f.appending {
		if item.ConversationID == conversation && item.InterruptOperationID != "" {
			out = append(out, item)
		}
	}
	return out
}
