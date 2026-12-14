package conversation

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// appendQueueLog writes the queued line of a new item; the caller logs a
// failure.
func (s *Store) appendQueueLog(item seam.InboxItem, replay *inboxReplay) error {
	q, err := s.inboxQueue()
	if err != nil {
		return err
	}
	return q.queued(replayQueueLine(item, replay))
}

// requeueQueueLog writes the queued line of an item the log holds open again
// (inbox_queue_log.go requeued).
func (s *Store) requeueQueueLog(line inboxQueueLine) error {
	q, err := s.inboxQueue()
	if err != nil {
		return err
	}
	_, err = q.requeued(line)
	return err
}

// writeInboxQueueLine appends the queued line of a message the person or a
// steer just sent. A message whose line did not save is not queued: the
// caller refuses it, so the sender sees it was not taken instead of losing it
// at the next restart.
func (s *Store) writeInboxQueueLine(item seam.InboxItem, replay *inboxReplay, route string) error {
	err := s.appendQueueLog(item, replay)
	if err == nil {
		return nil
	}
	s.log.Warn("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
		"route", route, "cause", err.Error(), "effect", "the message is not queued; the sender is told to send it again")
	return journalError(seam.CodeDispatchJournalFailed, "inbox_queue_write_failed", "This message could not be saved, so it was not queued. Send it again.")
}

// settleQueuedInbox writes that the items left the queue. A failed write is
// logged: the item can be offered again after a restart.
func settleQueuedInbox(log *slog.Logger, h *homes.Homes, items []seam.InboxItem, cause string) {
	if len(items) == 0 {
		return
	}
	q, err := processFlight.inboxQueueAt(h)
	for _, item := range items {
		wrote := false
		if q != nil {
			wrote, err = q.settled(item.ItemID, cause)
		}
		switch {
		case err != nil:
			log.Warn("conversation.inbox.queue_settle_failed", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "settle_cause", cause, "cause", err.Error(), "effect", "the message can be offered again after a restart")
		case wrote:
			log.Debug("conversation.inbox.queue_settled", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "settle_cause", cause)
		}
	}
}

func (s *Store) settleInboxQueued(items []seam.InboxItem, cause string) {
	settleQueuedInbox(s.log, s.homes, items, cause)
}

// holdArchivedInbox writes the queued lines that hold an archived
// conversation's waiting messages for review. A failed write is logged: a
// restart holds them the same way while their conversation is not listed.
func holdArchivedInbox(h *homes.Homes, lines []inboxQueueLine) {
	if len(lines) == 0 {
		return
	}
	q, err := processFlight.inboxQueueAt(h)
	for _, line := range lines {
		if q != nil {
			_, err = q.requeued(line)
		}
		if err != nil {
			slog.Default().Warn("conversation.inbox.archive_hold_write_failed", "module", "conversation", "conversation_id", line.Item.ConversationID,
				"item_id", line.ItemID, "cause", err.Error(), "effect", "a restart still holds the message for review while its conversation is archived")
		}
	}
}
