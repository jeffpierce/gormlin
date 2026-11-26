package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// writeInboxQueueLine appends the saved copy of a queued message and reports
// whether a line may now exist (the record's settle line depends on it). The
// message is queued from this process's memory either way, so a failed write is
// logged and never returned.
func (s *Store) writeInboxQueueLine(ctx context.Context, item seam.InboxItem, replay *inboxReplay, route string) bool {
	files, err := settledFiles(s.transcriptFiles)
	if err == nil {
		err = files.AppendFact(ctx, string(item.ConversationID), factInboxQueue, replayQueueLine(item, replay))
	}
	if err == nil {
		return true
	}
	var attempted *TranscriptAppendError
	maybe := errors.As(err, &attempted) && attempted.MayHaveWritten
	s.log.Warn("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
		"route", route, "may_have_written", maybe, "cause", err.Error(), "effect", "the message is queued from memory; its saved copy may be missing")
	return maybe
}
