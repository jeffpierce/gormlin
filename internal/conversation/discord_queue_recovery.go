package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only the queue can name an event whose journal write was interrupted.
// Restore each affected chat once and finish that write before offering the
// item. Failure keeps just that item for the next restore.
func (s *Store) repairDiscordQueue(ctx context.Context, q *inboxQueueLog, lines []inboxQueueLine) ([]inboxQueueLine, error) {
	var retry []inboxQueueLine
	var cause error
	ready := lines[:0]
	loaded := make(map[seam.OpaqueID]error)
	for _, line := range lines {
		if line.Replay != nil && line.Replay.Discord != nil && s.conversationPlaceOf(line.Item.ConversationID) == placeListed {
			if err := s.restoreDiscordEvent(ctx, line, loaded); err != nil {
				retry = append(retry, line)
				cause = errors.Join(cause, err)
				s.log.Warn("conversation.discord.inbox_recovery_failed", "module", "conversation", "item_id", line.ItemID,
					"conversation_id", line.Item.ConversationID, "cause", err.Error(), "effect", "the item stays in the queue for the next restore")
				continue
			}
		}
		ready = append(ready, line)
	}
	if len(retry) > 0 {
		q.mu.Lock()
		q.replay = retry
		q.mu.Unlock()
	}
	return ready, cause
}

func (s *Store) restoreDiscordEvent(ctx context.Context, line inboxQueueLine, loaded map[seam.OpaqueID]error) error {
	id, event := line.Item.ConversationID, line.Replay.Discord
	key := [2]string{string(event.IntegrationID), event.EventID}
	known := func() bool {
		discordState.mu.Lock()
		defer discordState.mu.Unlock()
		source, ok := discordState.sources[key]
		return ok && (!source.rebuilt || source.item == event.ItemID && source.queued || source.item != event.ItemID && source.lineAt.After(line.Item.CreatedAt))
	}
	if known() {
		return nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if _, done := loaded[id]; !done {
		_, _, loaded[id] = files.scanDiscordFacts(id)
	}
	if err := loaded[id]; err != nil {
		return err
	}
	if known() {
		return nil
	}
	if err := files.AppendFact(ctx, string(id), factDiscordEventAdmitted, event); err != nil {
		return fmt.Errorf("restore Discord event for inbox item %s: %w", line.ItemID, err)
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err = applyDiscordFact(id, factDiscordEventAdmitted, line.Item.CreatedAt, raw); err != nil {
		return err
	}
	s.log.Info("conversation.discord.queued_event_restored", "module", "conversation", "item_id", line.ItemID,
		"conversation_id", id, "event_id", event.EventID)
	return nil
}
