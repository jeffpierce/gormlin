package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readInboxRestoreNewest restores items the summary says are still waiting.
// It stops at each item's oldest queue line, after its complete disposition
// evidence and original arrival order are available.
func (f *TranscriptFiles) readInboxRestoreNewest(ctx context.Context, id string, archived bool, sum *transcriptSummary) ([]restoredInboxItem, transcriptScanStats, error) {
	if err := ctx.Err(); err != nil {
		return nil, transcriptScanStats{}, err
	}
	if sum.InboxUnread != "" {
		return nil, transcriptScanStats{}, errors.New(sum.InboxUnread)
	}
	wanted := make(map[seam.OpaqueID]bool, len(sum.WaitingInbox))
	for _, raw := range sum.WaitingInbox {
		wanted[seam.OpaqueID(raw)] = true
	}
	if len(wanted) == 0 {
		return nil, transcriptScanStats{}, nil
	}
	path, transcript, err := f.path(id)
	if err != nil {
		return nil, transcriptScanStats{}, err
	}
	queued := make(map[seam.OpaqueID]inboxQueueLine, len(wanted))
	queueFound := make(map[seam.OpaqueID]bool, len(wanted))
	firstQueue := make(map[seam.OpaqueID]inboxQueueLine, len(wanted))
	remainingQueues := make(map[seam.OpaqueID]int, len(wanted))
	legacyCounts := false
	observedQueueCounts := make(map[string]int)
	for item := range wanted {
		count, ok := sum.InboxQueueCounts[string(item)]
		if !ok || count < 1 {
			legacyCounts = true
		} else {
			remainingQueues[item] = count
		}
	}
	claimed := make(map[seam.OpaqueID]inboxClaimFact, len(wanted))
	claimFound := make(map[seam.OpaqueID]bool, len(wanted))
	aborted := map[seam.OpaqueID]bool{}
	review := map[seam.OpaqueID]string{}
	reviewFound := map[seam.OpaqueID]bool{}
	possible := map[seam.OpaqueID]seam.InboxItem{}
	possibleFound := map[seam.OpaqueID]bool{}
	var claimErr error
	var scanErr error
	allQueuesFound := func() bool {
		for item := range wanted {
			if !queueFound[item] || firstQueue[item].Item == nil {
				return false
			}
		}
		return true
	}
	setPossible := func(item seam.InboxItem, newestFirst bool) {
		if !wanted[item.ItemID] || newestFirst && possibleFound[item.ItemID] {
			return
		}
		possible[item.ItemID], possibleFound[item.ItemID] = item, true
	}
	stats, err := f.scanTranscriptNewest(ctx, id, transcript, "inbox_unclaimed", time.Time{}, func(line transcriptFileLine, newestFirst bool) bool {
		if line.Kind == factKinds && line.Fact == factInboxClaim {
			var fact inboxClaimFact
			if decodeErr := json.Unmarshal(line.Value, &fact); decodeErr != nil {
				if newestFirst || claimErr == nil {
					claimErr = fmt.Errorf("decode inbox claim %s: %w", line.EntryID, decodeErr)
				}
			} else if fact.Phase == "claim_aborted" {
				aborted[fact.ClaimID] = true
			} else {
				for _, item := range fact.Items {
					if wanted[item] && (!newestFirst || !claimFound[item]) {
						claimed[item], claimFound[item] = fact, true
					}
				}
			}
		}
		if line.Kind == factKinds && line.Fact == factInboxQueue {
			var q inboxQueueLine
			if decodeErr := json.Unmarshal(line.Value, &q); decodeErr != nil {
				scanErr = fmt.Errorf("decode inbox_queue line %s: %w", line.EntryID, decodeErr)
				return false
			}
			if q.Op == inboxLineReview && wanted[q.ItemID] && (!newestFirst || !reviewFound[q.ItemID]) {
				review[q.ItemID], reviewFound[q.ItemID] = q.Cause, true
			}
			if q.Item != nil && wanted[q.ItemID] {
				if legacyCounts {
					observedQueueCounts[string(q.ItemID)]++
				}
				if !newestFirst || !queueFound[q.ItemID] {
					queued[q.ItemID], queueFound[q.ItemID] = q, true
				}
				if !newestFirst {
					if firstQueue[q.ItemID].Item == nil {
						firstQueue[q.ItemID] = q
					}
				} else if legacyCounts {
					// Older summaries did not retain queue counts. Keep walking
					// toward the oldest queue line, overwriting this candidate.
					firstQueue[q.ItemID] = q
				} else if remainingQueues[q.ItemID] > 0 {
					remainingQueues[q.ItemID]--
					if remainingQueues[q.ItemID] == 0 {
						firstQueue[q.ItemID] = q
					}
				}
			}
		}
		if line.Kind == "message" && line.Message != nil {
			for _, item := range line.Message.InboxItems {
				item.OperationID = seam.OpaqueID(line.OperationID)
				setPossible(item, newestFirst)
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						if link.InboxItemID != "" {
							setPossible(seam.InboxItem{OperationID: seam.OpaqueID(line.OperationID), Boundary: link.Boundary, Sequence: turn.Sequence,
								ItemID: link.InboxItemID}, newestFirst)
						}
					}
				}
			}
		}
		if line.Kind == "admission" {
			var accepted seam.Accepted
			if decodeErr := json.Unmarshal(line.Accepted, &accepted); decodeErr != nil {
				scanErr = fmt.Errorf("decode admission %s: %w", line.EntryID, decodeErr)
				return false
			}
			for _, item := range accepted.InboxItems {
				item.OperationID = seam.OpaqueID(line.OperationID)
				setPossible(item, newestFirst)
			}
		}
		// Stop only at every waiting item's oldest queue line. Earlier claims,
		// handoffs, reviews and replay aborts cannot affect that item.
		return !newestFirst || legacyCounts || !allQueuesFound()
	})
	if scanErr != nil {
		return nil, stats, scanErr
	}
	if err != nil {
		return nil, stats, fmt.Errorf("read inbox restore evidence for %q: %w", id, err)
	}
	if stats.direction == "forward_gzip" {
		slog.Info("conversation inbox restore streamed compressed transcript", "module", "conversation", "conversation_id", id,
			"reason", "gzip cannot seek newest first; the still-waiting items' queue and claim evidence is streamed to EOF",
			"bytes_read", stats.bytes, "lines_decoded", stats.lines)
	}
	if legacyCounts && stats.direction == "backward" {
		slog.Info("conversation inbox restore scanned legacy queue history", "module", "conversation", "conversation_id", id,
			"reason", "the saved summary predates queue-line counts needed to identify each waiting item's first queue line",
			"bytes_read", stats.bytes, "lines_decoded", stats.lines, "stop", stats.stop,
			"effect", "queue counts are saved into the summary when the transcript still matches the scanned snapshot")
		f.saveLegacyQueueCounts(id, path, sum, observedQueueCounts)
	}
	if !allQueuesFound() {
		return nil, stats, fmt.Errorf("transcript summary says inbox items are waiting but their queue lines are missing")
	}
	if !archived && claimErr == nil {
		for _, q := range queued {
			if q.Replay == nil {
				continue
			}
			slog.Info("conversation inbox restore checks replay tail", "module", "conversation",
				"conversation_id", id, "reason", "a replay item is executable only when the transcript has no torn final line",
				"summary_lines", sum.Lines, "effect", "the strict tail check does not decode transcript lines")
			bytes, tailErr := checkTranscriptTail(path, transcript, sum.Lines)
			stats.bytes += bytes
			if tailErr != nil {
				claimErr = tailErr
			}
			break
		}
	}
	arrivals := make(map[seam.OpaqueID]inboxArrival, len(wanted))
	epochs := map[seam.OpaqueID]int{}
	for i, raw := range sum.WaitingInbox {
		item := seam.OpaqueID(raw)
		arrivalQueue := firstQueue[item]
		if arrivalQueue.Item == nil {
			arrivalQueue = queued[item]
		}
		arrivals[item] = inboxRestoreArrival(arrivalQueue, epochs, i)
	}
	order := make([]seam.OpaqueID, 0, len(wanted))
	for _, raw := range sum.WaitingInbox {
		order = append(order, seam.OpaqueID(raw))
	}
	sort.SliceStable(order, func(i, j int) bool {
		left, right := arrivals[order[i]], arrivals[order[j]]
		if left.epoch != right.epoch {
			return left.epoch < right.epoch
		}
		return left.sequence < right.sequence
	})
	out := make([]restoredInboxItem, 0, len(order))
	for _, itemID := range order {
		q := queued[itemID]
		item := *q.Item
		item.ConversationID, item.Send = seam.OpaqueID(id), q.Send
		if item.Send != nil {
			item.Send.ExpectedCredentialReference = q.Credential
		}
		item.State, item.Cause = seam.InboxStateFailed, inboxDeliveryUnknown
		_, hasPossible := possible[itemID]
		claim, hasClaim := claimed[itemID]
		switch {
		case archived:
			item.Cause = "conversation_archived"
		case review[itemID] != "":
			item.Cause = review[itemID]
		case q.Replay != nil && (!sum.Root || sum.Head == nil):
			item.Cause = "conversation_missing"
		case hasPossible:
			evidence := possible[itemID]
			item.OperationID, item.Boundary, item.Sequence = evidence.OperationID, evidence.Boundary, evidence.Sequence
		case hasClaim && !(q.Replay != nil && aborted[claim.ClaimID]):
			item.OperationID, item.Boundary, item.Sequence = claim.Operation, claim.Boundary, claim.Sequence
		case q.Replay != nil && q.Replay.Kind != "" && q.ItemID != "" && q.ItemID == item.ItemID && q.Send != nil && claimErr == nil:
			item.State, item.Cause = seam.InboxStatePending, ""
		}
		out = append(out, restoredInboxItem{item: item, replay: q.Replay})
	}
	return out, stats, claimErr
}

func (f *TranscriptFiles) saveLegacyQueueCounts(id, path string, sum *transcriptSummary, counts map[string]int) {
	info, err := statTranscript(path)
	if err != nil || info.Size() != sum.Size || info.ModTime().UnixNano() != sum.ModTime {
		return
	}
	b := f.book()
	b.mu.Lock()
	if b.entries[id] != sum {
		b.mu.Unlock()
		return
	}
	sum.InboxQueueCounts = counts
	b.dirty[id] = true
	b.mu.Unlock()
	f.saveSummary(id)
}
