package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discordInboxAttempt is one event's admission in this process. A redelivery
// of the same event while it is unfinished finishes it with the same item.
type discordInboxAttempt struct {
	mu         sync.Mutex
	target     seam.ConversationCoordinate
	attachment seam.ConversationAttachment
	item       seam.InboxItem
	event      discordEventLine
	queued     bool
	finished   bool
}

func (s *Store) finishDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission, key [2]string, a *discordInboxAttempt) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	if !a.mu.TryLock() {
		return out, admissionConflict("discord_admission_pending", "This Discord event is still being admitted. Retry after it finishes.")
	}
	defer a.mu.Unlock()
	if a.finished {
		discordState.mu.Lock()
		source := discordState.sources[key]
		discordState.mu.Unlock()
		return s.readDiscordAdmitted(ctx, admission.Endpoint, source)
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, err
	}
	id := a.item.ItemID
	// Publish the event to the journal only once its input survives a
	// restart. If the process stops between writes the queue owns recovery.
	replay := &inboxReplay{Kind: "discord", Principal: admission.Endpoint.PrincipalID, Discord: &a.event}
	if !a.queued {
		if err = s.appendQueueLog(a.item, replay); err != nil {
			return out, err
		}
		a.queued = true
	}
	if err = files.AppendFact(context.WithoutCancel(ctx), string(a.item.ConversationID), factDiscordEventAdmitted, a.event); err != nil {
		return out, err
	}
	f := s.flight()
	f.mu.Lock()
	f.inbox[id] = &inboxRecord{item: a.item, durable: true, replay: replay}
	delete(f.inboxSubmissions, id)
	f.mu.Unlock()
	discordState.mu.Lock()
	source := discordState.sources[key]
	if source.attempt == a {
		source.attempt = nil
		source.queued = true
		discordState.sources[key] = source
	}
	discordState.mu.Unlock()
	a.finished = true
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.item.ConversationID), 0)
	s.log.Info("conversation.discord.inbox_admitted", "module", "conversation", "item_id", id, "conversation_id", a.item.ConversationID,
		"integration_id", admission.Source.IntegrationID, "arrival_sequence", a.item.ArrivalSequence, "event_id", admission.Source.EventID)
	return seam.DiscordInboxReceipt{Conversation: a.target, Attachment: a.attachment, Item: a.item}, nil
}
