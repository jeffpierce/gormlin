package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Versions before the inbox queue log kept each queued message as an
// "inbox_queue" fact line in its conversation's transcript; a "settled" line,
// an "inbox_claim_v1" claim fact or a turn naming the item retired it. The
// first start of this version reads the newest 256 KiB of each active
// transcript, once, and carries every message still waiting there into the
// queue log; then it writes the marker file beside the log, so no later start
// reads a transcript for the inbox. Only the newest lines are read: they run
// to the end of the file, so whatever retired a message queued in them is in
// them too. The head is not read: a message queued there (while a new
// conversation's first reply ran) was delivered by a later turn in the unread
// middle, and carrying it over would deliver an old message again. Archived
// transcripts are not read: their messages were held for review, never
// delivered. Goal and job wakes are not carried: their owners put them back.
// The marker is written only when every carried message is in the log, so a
// start that failed part way reads the transcripts again; a message already
// in the log is not written twice.
const (
	legacyInboxQueueFact = "inbox_queue"
	legacyInboxClaimFact = "inbox_claim_v1"
)

// importLegacyInbox writes the waiting messages of the active transcripts to
// the queue log, once, and returns their queued lines for boot to put back. A
// transcript or file that cannot be read is logged with its path and cause.
func (s *Store) importLegacyInbox(ctx context.Context, q *inboxQueueLog) []inboxQueueLine {
	marker := strings.TrimSuffix(q.path, ".jsonl") + ".imported"
	if _, err := os.Stat(marker); err == nil || !errors.Is(err, os.ErrNotExist) {
		return nil // imported already, or the marker cannot be checked: never import twice on a guess
	}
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
			return nil
		}
		path, _, pathErr := files.path(t.id)
		if pathErr != nil {
			continue
		}
		newest, _, readErr := readTranscriptTail(path, t.id)
		if readErr != nil {
			s.log.Warn("conversation.inbox.legacy_transcript_unread", "module", "conversation", "conversation_id", t.id, "path", path,
				"cause", readErr.Error(), "effect", "messages an earlier version left queued in it are not carried over")
			continue
		}
		read++
		out = append(out, legacyWaitingInbox(t.id, newest)...)
	}
	seen := map[seam.OpaqueID]bool{}
	out = slices.DeleteFunc(out, func(line inboxQueueLine) bool { // moved by a rollover: queued in both
		dup := seen[line.ItemID]
		seen[line.ItemID] = true
		return dup
	})
	written, failed := 0, 0
	for i := range out {
		out[i].Item.ArrivalSequence = int64(i + 1) // older than anything this version queued
		if q.holds(out[i].ItemID) {
			continue
		}
		if err = q.queued(out[i]); err != nil {
			failed++
			s.log.Warn("conversation.inbox.legacy_import_write_failed", "module", "conversation", "path", q.path, "item_id", out[i].ItemID,
				"cause", err.Error(), "effect", "the message is put back for this run only; the next start carries it over again")
			continue
		}
		written++
	}
	if failed == 0 {
		if err = os.WriteFile(marker, nil, 0o600); err != nil {
			s.log.Warn("conversation.inbox.legacy_import_unmarked", "module", "conversation", "path", marker, "cause", err.Error(),
				"effect", "the next start reads the transcripts for earlier queued messages again")
		}
	}
	s.log.Info("conversation.inbox.legacy_imported", "module", "conversation", "receipt", true, "transcripts", len(listed),
		"transcripts_read", read, "items", len(out), "written", written, "write_failed", failed,
		"elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return out
}

// legacyWaitingInbox is the queued items of a transcript's newest lines that
// nothing retired, each with its latest content, in the order they were first
// queued. A goal or job wake is left to its owner. A line from before replay
// records (no producer) comes back failed for review, as those versions put it
// back: nothing says it was not delivered.
func legacyWaitingInbox(conversationID string, lines []transcriptFileLine) []inboxQueueLine {
	queued := map[seam.OpaqueID]inboxQueueLine{}
	var order []seam.OpaqueID
	gone := map[seam.OpaqueID]bool{}
	review := map[seam.OpaqueID]string{} // held for review when it was unarchived
	claims := map[seam.OpaqueID][]seam.OpaqueID{}
	for _, line := range lines {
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
		line := queued[id]
		if gone[id] || (line.Replay != nil && line.Replay.SourceOwned) {
			continue
		}
		item := *line.Item
		item.ConversationID, item.State, item.Cause = seam.OpaqueID(conversationID), seam.InboxStatePending, ""
		if cause, held := review[id]; held {
			item.State, item.Cause = seam.InboxStateFailed, cause
		} else if line.Replay == nil {
			item.State, item.Cause = seam.InboxStateFailed, "host_interrupted_delivery_unknown"
		}
		line.Op, line.Item, line.Cause = inboxLineQueue, &item, ""
		out = append(out, line)
	}
	return out
}
