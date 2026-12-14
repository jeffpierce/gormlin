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
// "inbox_queue" fact line in its conversation's transcript; a "settled" line
// or a turn naming the item retired it. The first start of this version reads
// the newest 256 KiB of each active transcript, once, and carries every
// message still waiting there into the queue log. Only the newest lines are
// read: they run to the end of the file, so whatever retired a message queued
// in them is in them too. The head is not read: a message queued there (while
// a new conversation's first reply ran) was delivered by a later turn in the
// unread middle, and carrying it over would deliver an old message again.
// Archived transcripts are not read: their messages were held for review,
// never delivered. Goal and job wakes are not carried: their owners put them
// back.
//
// The import finishes in two writes: the carried messages' queued lines
// (marked legacy) in one append to the queue log, then the marker file beside
// it. A message is put back only when the marker is there, so no start puts a
// carried message back while the import could still run again, and once the
// marker is there no start reads a transcript for the inbox. A start that
// cannot read a transcript, write the lines or check or write the marker logs
// the path and cause and puts no carried message back; the next start tries
// again, and a line already in the log is not written twice.
const (
	legacyInboxQueueFact = "inbox_queue"
	legacyInboxClaimFact = "inbox_claim_v1"
	// inboxDeliveryUnknown marks a carried message an earlier version had
	// claimed for a turn with no sign the turn started: it comes back failed,
	// for review, as those versions put it back.
	inboxDeliveryUnknown = "host_interrupted_delivery_unknown"
)

// importLegacyInbox carries the waiting messages of the active transcripts
// into the queue log, once. It returns the ones the log did not hold yet and
// whether the import is finished; until it is, boot puts back no legacy line.
func (s *Store) importLegacyInbox(ctx context.Context, q *inboxQueueLog, logErr error) ([]inboxQueueLine, bool) {
	marker := strings.TrimSuffix(q.path, ".jsonl") + ".imported"
	_, err := os.Stat(marker)
	if err == nil {
		return nil, true
	}
	skipped := func(path, step string, cause error, extra ...any) ([]inboxQueueLine, bool) {
		s.log.Warn("conversation.inbox.legacy_import_failed", append([]any{"module", "conversation", "path", path, "step", step, "cause", cause.Error(),
			"effect", "no message an earlier version left queued is put back at this start; the next start tries again"}, extra...)...)
		return nil, false
	}
	switch {
	case !errors.Is(err, os.ErrNotExist):
		return skipped(marker, "check_marker", err)
	case logErr != nil:
		return skipped(q.path, "read_queue_log", logErr)
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, false // no transcript folder: nothing an earlier version could have left
	}
	started := time.Now()
	listed, err := files.listTranscripts(ctx)
	if err != nil {
		return skipped(files.root, "list_transcripts", err)
	}
	var out []inboxQueueLine
	for _, t := range listed {
		if err = ctx.Err(); err != nil {
			return skipped(files.root, "read_transcripts", err)
		}
		path, _, err := files.path(t.id)
		var newest []transcriptFileLine
		if err == nil {
			newest, _, err = readTranscriptTail(path, t.id)
		}
		if err != nil {
			return skipped(path, "read_transcript", err, "conversation_id", t.id)
		}
		out = append(out, legacyWaitingInbox(t.id, newest)...)
	}
	seen := map[seam.OpaqueID]bool{}
	out = slices.DeleteFunc(out, func(line inboxQueueLine) bool { // moved by a rollover: queued in both
		dup := seen[line.ItemID] || q.holds(line.ItemID) // written by a start that did not finish
		seen[line.ItemID] = true
		return dup
	})
	for i := range out {
		out[i].Item.ArrivalSequence = int64(i + 1) // older than anything this version queued
	}
	if len(out) > 0 {
		if err = q.queued(out...); err != nil {
			return skipped(q.path, "write_queue_log", err, "items", len(out))
		}
	}
	if err = os.WriteFile(marker, nil, 0o600); err != nil {
		return skipped(marker, "write_marker", err)
	}
	s.log.Info("conversation.inbox.legacy_imported", "module", "conversation", "receipt", true, "transcripts", len(listed),
		"items", len(out), "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path, "marker", marker)
	return out, true
}

// legacyWaitingInbox is the queued items of a transcript's newest lines that
// nothing retired, each with its latest content, in the order they were first
// queued. A goal or job wake is left to its owner. A line from before replay
// records (no producer), or one a claim took with no turn after it, comes back
// failed for review, as those versions put it back: nothing says it was not
// delivered.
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
	// A claim was written before its turn reached the model; a turn that
	// started names the item in its admission or message (gone above).
	claimed := map[seam.OpaqueID]bool{}
	for _, items := range claims {
		for _, id := range items {
			claimed[id] = true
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
		} else if line.Replay == nil || claimed[id] {
			item.State, item.Cause = seam.InboxStateFailed, inboxDeliveryUnknown
		}
		line.Op, line.Item, line.Cause, line.Legacy = inboxLineQueue, &item, "", true
		out = append(out, line)
	}
	return out
}
