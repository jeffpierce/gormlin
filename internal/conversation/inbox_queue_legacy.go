package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Versions before the inbox queue log kept each queued message as an
// "inbox_queue" fact line in its conversation's transcript; a "settled" line,
// an "inbox_claim_v1" claim fact or a turn naming the item retired it. Those
// versions looked for waiting messages in the head and tail of each transcript
// (the window the conversation list reads). The first start that finds no
// queue log reads that same window of each listed transcript once, carries
// every message still waiting there into the queue log, and creates the file,
// so no later start reads a transcript for the inbox.
const (
	legacyInboxQueueFact = "inbox_queue"
	legacyInboxClaimFact = "inbox_claim_v1"
)

// importLegacyInbox writes the waiting messages of the listed transcripts to
// the queue log and returns their queued lines for boot to put back. A
// transcript or file that cannot be read is logged with its path and cause.
func (s *Store) importLegacyInbox(ctx context.Context, q *inboxQueueLog) []inboxQueueLine {
	started := time.Now()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil // no transcripts, so nothing earlier versions could have left
	}
	listed, err := files.listTranscripts(ctx)
	if err != nil {
		s.log.Warn("conversation.inbox.legacy_import_failed", "module", "conversation", "path", files.root, "cause", err.Error(),
			"effect", "messages an earlier version left queued are not carried over; the next start tries again")
		return nil
	}
	var out []inboxQueueLine
	read := 0
	for _, t := range listed {
		if ctx.Err() != nil {
			break
		}
		path, transcriptID, pathErr := files.path(t.id)
		if pathErr != nil {
			continue
		}
		state, readErr := readTranscriptLite(path, t.id, transcriptID)
		if readErr != nil {
			s.log.Warn("conversation.inbox.legacy_transcript_unread", "module", "conversation", "conversation_id", t.id, "path", path,
				"cause", readErr.Error(), "effect", "messages an earlier version left queued in it are not carried over")
			continue
		}
		read++
		out = append(out, legacyWaitingInbox(t.id, state)...)
	}
	written := 0
	for _, line := range out {
		if err = q.queued(line); err != nil {
			s.log.Warn("conversation.inbox.legacy_import_write_failed", "module", "conversation", "path", q.path, "item_id", line.ItemID,
				"cause", err.Error(), "effect", "the message is put back for this run only")
			continue
		}
		written++
	}
	if ctx.Err() == nil {
		if err = q.create(); err != nil {
			s.log.Warn("conversation.inbox.legacy_import_failed", "module", "conversation", "path", q.path, "cause", err.Error(),
				"effect", "the next start reads the transcripts for earlier queued messages again")
		}
	}
	s.log.Info("conversation.inbox.legacy_imported", "module", "conversation", "receipt", true, "transcripts", len(listed),
		"transcripts_read", read, "items", len(out), "written", written, "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return out
}

// legacyWaitingInbox is the queued items of one transcript window that nothing
// retired, each with its latest content, in the order they were first queued.
func legacyWaitingInbox(conversationID string, state *transcriptFileState) []inboxQueueLine {
	queued := map[seam.OpaqueID]inboxQueueLine{}
	var order []seam.OpaqueID
	gone := map[seam.OpaqueID]bool{}
	review := map[seam.OpaqueID]string{} // held for review when it was unarchived
	claims := map[seam.OpaqueID][]seam.OpaqueID{}
	for _, line := range state.ordered {
		switch {
		case line.Kind == factKinds && line.Fact == legacyInboxQueueFact:
			var q inboxQueueLine
			if json.Unmarshal(line.Value, &q) != nil || q.ItemID == "" {
				continue
			}
			if q.Op == inboxLineSettle {
				gone[q.ItemID] = true
			} else if q.Op == "review" {
				review[q.ItemID] = q.Cause
			} else if q.Item != nil {
				if _, seen := queued[q.ItemID]; !seen {
					order = append(order, q.ItemID)
				}
				queued[q.ItemID] = q
			}
		case line.Kind == factKinds && line.Fact == legacyInboxClaimFact:
			var claim struct {
				Phase string          `json:"phase"`
				ID    seam.OpaqueID   `json:"claim_id"`
				Items []seam.OpaqueID `json:"item_ids"`
			}
			if json.Unmarshal(line.Value, &claim) == nil {
				if claim.Phase == "claim_aborted" {
					delete(claims, claim.ID)
				} else {
					claims[claim.ID] = append(claims[claim.ID], claim.Items...)
				}
			}
		case line.Kind == "admission":
			var accepted seam.Accepted
			if json.Unmarshal(line.Accepted, &accepted) == nil {
				for _, item := range accepted.InboxItems {
					gone[item.ItemID] = true
				}
			}
		case line.Kind == "message" && line.Message != nil:
			for _, item := range line.Message.InboxItems {
				gone[item.ItemID] = true
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						gone[link.InboxItemID] = true
					}
				}
			}
		}
	}
	for _, items := range claims {
		for _, id := range items {
			gone[id] = true
		}
	}
	var out []inboxQueueLine
	for _, id := range order {
		if gone[id] {
			continue
		}
		line := queued[id]
		item := *line.Item
		item.ConversationID, item.State, item.Cause = seam.OpaqueID(conversationID), seam.InboxStatePending, ""
		if cause, held := review[id]; held {
			item.State, item.Cause = seam.InboxStateFailed, cause
		}
		line.Op, line.Item, line.Cause = inboxLineQueue, &item, ""
		out = append(out, line)
	}
	return out
}
