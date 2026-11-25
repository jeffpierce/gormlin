package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnclaimedInboxItems reads every transcript whose summary names a queued
// message with no settlement and returns unclaimed content as
// delivery-unknown, never runnable pending work. Each item belongs to the
// conversation holding its file; one conversation's items keep the order of
// their queue lines in its transcript. Neither CreatedAt (a wall clock) nor
// ArrivalSequence (a per-process counter that restarts at every start, shared
// by all conversations) can order items written by different starts, so no
// sort is applied. scanned counts the transcripts known.
func (f *TranscriptFiles) UnclaimedInboxItems(ctx context.Context) (out []seam.InboxItem, scanned, failed int, err error) {
	entries, err := f.summaries(ctx)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("conversation: list transcripts for inbox restore: %w", err)
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, scanned, failed, err
		}
		scanned++
		var scanErr error
		switch {
		case entry.sum.Unreadable != "":
			scanErr = errors.New(entry.sum.Unreadable)
		case len(entry.sum.WaitingInbox) > 0 || entry.sum.InboxUnread != "":
			f.noteOpened(entry.id, "waiting_message")
			var items []seam.InboxItem
			items, scanErr = f.unclaimedInConversation(ctx, entry.id)
			out = append(out, items...)
		}
		if scanErr != nil {
			failed++
			slog.Error("inbox restore failed for a transcript", "module", "conversation", "conversation_id", entry.id, "cause", scanErr.Error())
		}
	}
	return out, scanned, failed, nil
}

func (f *TranscriptFiles) unclaimedInConversation(ctx context.Context, conversationID string) ([]seam.InboxItem, error) {
	defer f.lockConv(conversationID, "inbox_unclaimed")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	queued := map[seam.OpaqueID]*seam.InboxItem{}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return nil, err
	}
	possible := map[seam.OpaqueID]seam.InboxItem{}
	var order []seam.OpaqueID
	gone := map[seam.OpaqueID]bool{}
	for _, line := range state.ordered {
		switch {
		case line.Kind == factKinds && line.Fact == factInboxQueue:
			var q inboxQueueLine
			if err = json.Unmarshal(line.Value, &q); err != nil {
				return nil, fmt.Errorf("decode inbox_queue line %s: %w", line.EntryID, err)
			}
			if q.Op == inboxLineSettle {
				gone[q.ItemID] = true
			} else if q.Item != nil {
				item := *q.Item
				item.Send = q.Send
				if queued[q.ItemID] == nil {
					order = append(order, q.ItemID)
				}
				queued[q.ItemID] = &item
			}
		case line.Kind == "message" && line.Message != nil:
			committed := projection.entries[line.EntryID]
			for _, item := range line.Message.InboxItems {
				if committed {
					gone[item.ItemID] = true
				} else {
					item.OperationID = seam.OpaqueID(line.OperationID)
					possible[item.ItemID] = item
				}
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						if committed {
							gone[link.InboxItemID] = true
						} else if link.InboxItemID != "" {
							possible[link.InboxItemID] = seam.InboxItem{OperationID: seam.OpaqueID(line.OperationID), Boundary: link.Boundary, Sequence: turn.Sequence}
						}
					}
				}
			}
		case line.Kind == "admission":
			var accepted seam.Accepted
			if err = json.Unmarshal(line.Accepted, &accepted); err != nil {
				return nil, fmt.Errorf("decode admission %s: %w", line.EntryID, err)
			}
			for _, item := range accepted.InboxItems {
				gone[item.ItemID] = true
			}
		}
	}
	var out []seam.InboxItem
	for _, id := range order {
		if gone[id] {
			continue
		}
		item := *queued[id]
		item.ConversationID = seam.OpaqueID(conversationID)
		// Four-homes makes queued work process-local. Absence of a body is
		// not proof of no handoff: the previous host may have stopped before
		// retaining it. Keep content for review, never rebuild executable work.
		item.State, item.Cause = seam.InboxStateFailed, "host_interrupted_delivery_unknown"
		if evidence, ok := possible[id]; ok {
			item.State, item.Cause = seam.InboxStateFailed, "host_interrupted_delivery_unknown"
			item.OperationID, item.Boundary, item.Sequence = evidence.OperationID, evidence.Boundary, evidence.Sequence
		}
		out = append(out, item)
	}
	return out, nil
}

// RestoreDurableInbox settles, once, every message that was still waiting when
// the previous host closed. A message that was not handed to the model before
// the program closed is not sent by the next start and is not put back on the
// screen: its transcript gets one settled line, so no later start finds it
// again. Its text stays in the transcript's queue line.
func (s *Store) RestoreDurableInbox(ctx context.Context) error {
	f := s.flight()
	f.mu.Lock()
	done := f.restored
	f.mu.Unlock()
	if done {
		return nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	started := time.Now()
	items, scanned, failed, err := files.UnclaimedInboxItems(ctx)
	if err != nil {
		return err
	}
	files.notePass("inbox", started, scanned)
	f.mu.Lock()
	if f.restored {
		f.mu.Unlock()
		return nil
	}
	waiting := make([]seam.InboxItem, 0, len(items))
	for _, item := range items {
		// An item this process already holds is live work, not a leftover.
		if f.inbox[item.ItemID] != nil || f.inboxSubmissions[item.ItemID] != nil || f.rehomeAttempts[item.ItemID] != nil ||
			f.live[item.ItemID] != nil || f.wakes[item.ItemID] != nil {
			continue
		}
		waiting = append(waiting, item)
	}
	f.restored = true
	f.mu.Unlock()
	settled, unsettled := 0, 0
	for _, item := range waiting {
		if err := appendInboxSettledContext(ctx, files, item.ConversationID, item.ItemID, "host_closed_before_delivery"); err != nil {
			unsettled++
			s.log.Warn("conversation.inbox.leftover_not_settled", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "origin", item.Origin, "cause", err.Error(),
				"effect", "the message is not sent and not shown; the next start settles it")
			continue
		}
		settled++
		s.log.Info("conversation.inbox.leftover_settled", "module", "conversation", "receipt", true,
			"conversation_id", item.ConversationID, "item_id", item.ItemID, "origin", item.Origin, "created_at", item.CreatedAt,
			"cause", "host_closed_before_delivery", "effect", "the message is not sent and not shown; its text stays in the transcript")
	}
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "leftover_items", len(waiting),
		"settled", settled, "not_settled", unsettled, "files_scanned", scanned, "failed_files", failed,
		"elapsed_ms", time.Since(started).Milliseconds())
	return nil
}
