package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishInboxSubmission holds the exact item reservation across unlocked I/O.
// The caller also holds the conversation lifecycle lease. flight.mu is held
// on entry and return, including when the control caller publishes its receipt.
func (s *Store) finishInboxSubmission(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt) (seam.InboxItem, error) {
	item := pending.item
	if pending.writing {
		return seam.InboxItem{}, journalError(seam.CodeConversationBusy, "inbox_item_submitting", "This message is still being queued.")
	}
	started := time.Now()
	route := "queue"
	if pending.control != nil {
		route = "live_control"
	}
	durable, err := s.persistInboxSubmission(ctx, f, pending, route)
	if err != nil {
		s.log.Warn("conversation.inbox.queue_reconcile_failed", "module", "conversation", "conversation_id", item.ConversationID,
			"item_id", item.ItemID, "route", route, "cause", err.Error())
		return seam.InboxItem{}, err
	}
	if f.inboxSubmissions[item.ItemID] != pending || f.inbox[item.ItemID] != nil || f.live[item.ItemID] != nil ||
		f.rehomeAttempts[item.ItemID] != nil || f.wakes[item.ItemID] != nil || f.interruptRetries[item.ItemID] != nil {
		return seam.InboxItem{}, inboxIdentityConflict()
	}
	delete(f.inboxSubmissions, item.ItemID)
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: durable, replay: submissionReplay(pending)}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
		"origin", item.Origin, "state", "pending", "mode", pending.mode, "arrival_sequence", item.ArrivalSequence, "route", route, "append_ms", time.Since(started).Milliseconds())
	return item, nil
}

// inboxWritingLocked gates delivery and rehome of this conversation's batch
// until its local writer publishes. Inbox reads still see committed memory.
func (f *flightMemory) inboxWritingLocked(conversation seam.OpaqueID) bool {
	for _, submission := range f.inboxSubmissions {
		if submission.writing && submission.item.ConversationID == conversation {
			return true
		}
	}
	for _, row := range f.inbox {
		if row.mutating && row.item.ConversationID == conversation {
			return true
		}
	}
	return false
}

func (s *Store) persistInboxSubmission(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt, route string) (bool, error) {
	item, cause := pending.item, pending.cause
	pending.writing = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		pending.writing = false
		announceQuietChange()
	}()
	if cause != nil {
		// A retained attempt may already have its exact fact. Never replay that
		// append under a fresh entry identity.
		line := replayQueueLine(item, submissionReplay(pending))
		found, err := reconcileTranscriptFact(ctx, string(item.ConversationID), factInboxQueue, line, cause, s.transcriptFiles)
		if err != nil || found {
			return found, err
		}
	}
	return s.writeInboxQueueLine(ctx, item, submissionReplay(pending), route), nil
}
