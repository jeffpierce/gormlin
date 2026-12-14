package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// writeInboxQueueLine appends the queued line of a message to the inbox queue
// log and reports whether it was written (the record's settle line depends on
// it). The message is queued from this process's memory either way, so a
// failed write is logged and never returned.
func (s *Store) writeInboxQueueLine(_ context.Context, item seam.InboxItem, replay *inboxReplay, route string) bool {
	err := s.appendQueueLog(item, replay)
	if err == nil {
		return true
	}
	s.log.Warn("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
		"route", route, "cause", err.Error(), "effect", "the message is queued from memory; a restart will not put it back")
	return false
}
