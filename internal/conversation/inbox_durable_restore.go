package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maxInboxRestoreFiles bounds the transcript files one boot scan reads.
	maxInboxRestoreFiles = 20000
	// maxInboxRestoreItems bounds the items one boot puts back in the inbox.
	maxInboxRestoreItems = 10000
)

// UnclaimedInboxItems reads every transcript that holds inbox_queue lines and
// returns, in original order, unclaimed content as delivery-unknown, never
// runnable pending work. Each item belongs to the conversation holding its file.
func (f *TranscriptFiles) UnclaimedInboxItems(ctx context.Context) (out []seam.InboxItem, scanned, failed int, err error) {
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("conversation: list transcripts for inbox restore: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if err = ctx.Err(); err != nil {
			return nil, scanned, failed, err
		}
		if scanned >= maxInboxRestoreFiles {
			slog.Warn("inbox restore stopped at its transcript file bound", "effect", "inbox items in older transcripts are not restored", "module", "conversation", "bound_files", maxInboxRestoreFiles)
			break
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil {
			continue
		}
		scanned++
		has, scanErr := f.hasFact(string(raw), factInboxQueue)
		if scanErr == nil && has {
			var items []seam.InboxItem
			items, scanErr = f.unclaimedInConversation(ctx, string(raw))
			out = append(out, items...)
		}
		if scanErr != nil {
			failed++
			slog.Error("inbox restore failed for a transcript", "module", "conversation", "conversation_id", string(raw), "cause", scanErr.Error())
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ArrivalSequence < out[j].ArrivalSequence
	})
	return out, scanned, failed, nil
}

func (f *TranscriptFiles) unclaimedInConversation(ctx context.Context, conversationID string) ([]seam.InboxItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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

// RestoreDurableInbox recovers unclaimed content for review, not execution.
// Queue facts preserve operator text but never authorize a new process to send.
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
	items, reconcileErr := s.reconcileRestoredInbox(ctx, items)
	if reconcileErr != nil {
		s.log.Error("conversation.inbox.restore_rehome_ambiguous", "module", "conversation", "cause", reconcileErr.Error(),
			"effect", "ambiguous items remain on disk; other items are restored and placement can be retried")
	}
	files.notePass("inbox", started, scanned)
	if len(items) > maxInboxRestoreItems {
		s.log.Warn("conversation.inbox.restore_bound", "effect", "inbox items past the bound are not restored", "module", "conversation", "bound_items", maxInboxRestoreItems, "found_items", len(items))
		items = items[:maxInboxRestoreItems]
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restored {
		return nil
	}
	restored := 0
	blocked := 0
	for _, item := range items {
		if _, exists := f.inbox[item.ItemID]; exists {
			continue
		}
		if f.inboxSubmissions[item.ItemID] != nil || f.rehomeAttempts[item.ItemID] != nil || f.live[item.ItemID] != nil || f.wakes[item.ItemID] != nil {
			blocked++
			s.log.Warn("conversation.inbox.restore_identity_held", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
				"effect", "saved item remains on disk and restore will retry after the active identity is resolved")
			continue
		}
		item.Revision, item.ArrivalSequence = 1, f.nextInboxSequence()
		s.log.Warn("conversation.inbox.interrupted_delivery_unknown", "module", "conversation", "receipt", true,
			"conversation_id", item.ConversationID, "item_id", item.ItemID, "operation_id", item.OperationID,
			"effect", "delivery may have occurred; item restored for operator review without automatic replay")
		f.inbox[item.ItemID] = &inboxRecord{item: item, durable: true}
		restored++
	}
	f.restored = reconcileErr == nil && blocked == 0
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "item_count", restored,
		"files_scanned", scanned, "failed_files", failed)
	return reconcileErr
}
