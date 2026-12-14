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
	if err := s.persistInboxSubmission(f, pending, route); err != nil {
		// Not queued: a retry of the same item starts a new submission.
		if f.inboxSubmissions[item.ItemID] == pending {
			delete(f.inboxSubmissions, item.ItemID)
		}
		return seam.InboxItem{}, err
	}
	if f.inboxSubmissions[item.ItemID] != pending || f.inbox[item.ItemID] != nil || f.live[item.ItemID] != nil ||
		f.rehomeAttempts[item.ItemID] != nil || f.wakes[item.ItemID] != nil || f.interruptRetries[item.ItemID] != nil {
		s.withdrawConflictingLine(f, pending)
		return seam.InboxItem{}, inboxIdentityConflict()
	}
	delete(f.inboxSubmissions, item.ItemID)
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: true, replay: submissionReplay(pending)}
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

func (s *Store) persistInboxSubmission(f *flightMemory, pending *inboxSubmissionAttempt, route string) error {
	pending.writing = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		pending.writing = false
		announceQuietChange()
	}()
	return s.writeInboxQueueLine(pending.item, submissionReplay(pending), route)
}

// withdrawConflictingLine undoes the queued line a refused submission wrote
// while flight.mu was free and another record took the item id: that record's
// own line is written back when it has one, and with no other holder the line
// is settled, so a restart does not bring back a message nobody queued. A
// holder still writing its own line keeps it. f.mu is held on entry and return.
func (s *Store) withdrawConflictingLine(f *flightMemory, pending *inboxSubmissionAttempt) {
	id := pending.item.ItemID
	var restore *inboxQueueLine
	if other := f.inbox[id]; other != nil && other.durable {
		line := replayQueueLine(other.item, other.replay)
		if other.item.State == seam.InboxStateFailed {
			line.Item.State, line.Item.Cause = other.item.State, other.item.Cause
		}
		restore = &line
	} else if other == nil && ((f.inboxSubmissions[id] != nil && f.inboxSubmissions[id] != pending) || f.live[id] != nil ||
		f.rehomeAttempts[id] != nil || f.wakes[id] != nil || f.interruptRetries[id] != nil) {
		return
	}
	f.mu.Unlock()
	defer f.mu.Lock()
	q, err := s.inboxQueue()
	if err == nil && restore != nil {
		_, err = q.requeued(*restore)
	} else if err == nil {
		_, err = q.settled(id, "identity_conflict")
	}
	if err != nil {
		s.log.Warn("conversation.inbox.conflict_line_unwithdrawn", "module", "conversation", "conversation_id", pending.item.ConversationID,
			"item_id", id, "cause", err.Error(), "effect", "a restart can bring back the refused message's line")
	}
}
