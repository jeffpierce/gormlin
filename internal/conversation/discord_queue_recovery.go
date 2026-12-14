package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failed transfer blocks another attempt at that same source. It does not
// prevent an unrelated job or Discord event from entering a readable queue.
type inboxTransferError struct {
	cause   error
	pending []inboxQueueLine
}

func (e *inboxTransferError) Error() string { return e.cause.Error() }
func (e *inboxTransferError) Unwrap() error { return e.cause }

func (s *Store) restoreBeforeTransfer(ctx context.Context, same func(*inboxReplay) bool) error {
	err := s.RestoreDurableInbox(ctx)
	failed, ok := err.(*inboxTransferError)
	if !ok {
		return err
	}
	for _, row := range failed.pending {
		if same(row.Replay) {
			return err
		}
	}
	return ctx.Err()
}

// Finish any interrupted source write before activating its queue item.
// On a real write failure, retain that line and restore the others.
func (s *Store) finishInboxTransfers(ctx context.Context, q *inboxQueueLog, lines []inboxQueueLine) ([]inboxQueueLine, error) {
	var retry []inboxQueueLine
	var cause error
	ready := lines[:0]
	loaded := make(map[seam.OpaqueID]error)
	for _, line := range lines {
		var err error
		if line.Replay != nil {
			switch {
			case line.Replay.Job != nil:
				err = s.enrollInboxResult(ctx, line.Replay)
			case line.Replay.Discord != nil && s.conversationPlaceOf(line.Item.ConversationID) == placeListed:
				err = s.restoreDiscordEvent(ctx, line, loaded)
			}
			if err != nil {
				retry = append(retry, line)
				cause = errors.Join(cause, err)
				s.log.Warn("conversation.inbox.source_write_failed", "module", "conversation", "item_id", line.ItemID,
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
		return ready, &inboxTransferError{cause: cause, pending: retry}
	}
	return ready, nil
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
