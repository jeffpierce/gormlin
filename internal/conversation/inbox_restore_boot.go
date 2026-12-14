package conversation

import (
	"context"
	"errors"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestoreDurableInbox puts the items the inbox queue log holds open (queued,
// with no settle line) back in the inbox, once per process and before the
// normal inbox activation enumerates pending owners. They go back in the
// order they first arrived: each queued line carries its item's arrival
// sequence, which the next sequence continues past, so the order does not
// depend on which of two concurrent writers reached the file first. A pending
// item goes back on the conversation it was queued for, or on the one a
// committed rollover continued that conversation in (a crash can land between
// the rollover and the move of its queue), as a live rollover moves only
// pending items. A failed item comes back failed, for review, on the
// conversation it was failed in. A pending item whose conversation is not in
// the list (archived) is held for review, failed with conversation_archived,
// and the log is told so, so it stays held after the conversation comes back.
// Goal and job wakes are put back by their owners, never from the log. Only a
// log file that cannot be read is an error in the log; a torn last line is
// skipped. The first start of this version carries what earlier versions left
// waiting in the transcripts into the log (inbox_queue_legacy.go); a carried
// message goes back only once that import finished.
func (s *Store) RestoreDurableInbox(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f := s.flight()
	f.restoreMu.Lock()
	defer f.restoreMu.Unlock()
	f.mu.Lock()
	done := f.restored
	f.mu.Unlock()
	if done {
		return nil
	}
	started := time.Now()
	q, err := s.inboxQueue()
	if err != nil {
		return err
	}
	lines, read := q.takeReplay()
	if read.err != nil {
		s.log.Error("conversation.inbox.queue_read_failed", "module", "conversation", "path", q.path, "cause", read.err.Error(),
			"effect", "messages queued before this start are not put back; the file is kept as it is")
	}
	if read.compactErr != nil {
		s.log.Warn("conversation.inbox.queue_compact_failed", "module", "conversation", "path", q.path, "cause", read.compactErr.Error(),
			"effect", "the settled lines stay in the file; the open ones are still put back")
	}
	imported, carried := s.importLegacyInbox(ctx, q, read.err)
	waiting := 0
	if !carried { // the upgrade import did not finish: its lines wait in the log for the start that finishes it
		lines = slices.DeleteFunc(lines, func(line inboxQueueLine) bool {
			if line.Legacy {
				waiting++
			}
			return line.Legacy
		})
	}
	lines = append(lines, imported...)
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Item.ArrivalSequence < lines[j].Item.ArrivalSequence })
	// Where each item goes is read before flight.mu is taken.
	targets := make([]seam.OpaqueID, len(lines))
	listed := make([]bool, len(lines))
	for i, line := range lines {
		targets[i] = line.Item.ConversationID
		if line.Item.State != seam.InboxStateFailed {
			targets[i] = s.rolloverTarget(ctx, targets[i])
		}
		listed[i] = s.conversationListed(targets[i])
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	n, holds := s.replayInbox(ctx, f, q, lines, targets, listed)
	// Held because its conversation is archived: the log says so, so the
	// message stays held for review after the conversation comes back.
	holdArchivedInbox(s.homes, holds)
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "replayed", n.replayed,
		"held_for_review", n.held, "followed_rollover", n.followed, "legacy_imported", len(imported), "legacy_waiting", waiting, "settled", read.settled,
		"source_owned", n.sourceOwned, "already_live", n.alreadyLive, "skipped_lines", read.skipped, "lines", read.lines, "bytes_read", read.bytes,
		"read_ms", read.elapsed.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return nil
}

type inboxReplayCounts struct{ replayed, held, followed, alreadyLive, sourceOwned int }

// replayInbox puts the lines, in arrival order, into the inbox under
// flight.mu and returns the hold lines to write for items whose conversation
// is archived.
func (s *Store) replayInbox(ctx context.Context, f *flightMemory, q *inboxQueueLog, lines []inboxQueueLine, targets []seam.OpaqueID, listed []bool) (inboxReplayCounts, []inboxQueueLine) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored = true
	f.bootInboxOrder = make(map[seam.OpaqueID]int)
	var n inboxReplayCounts
	var holds []inboxQueueLine
	for i, line := range lines {
		f.inboxSeq = max(f.inboxSeq, line.Item.ArrivalSequence)
		if line.Replay != nil && line.Replay.SourceOwned {
			n.sourceOwned++ // its goal or job owner puts it back, or withdrew it
			continue
		}
		item := *line.Item
		item.Send = line.Send
		if item.Send != nil {
			item.Send.ExpectedCredentialReference = line.Credential
		}
		item.OperationID, item.Boundary, item.Sequence = "", "", 0
		from := item.ConversationID
		if targets[i] != from {
			item.ConversationID = targets[i]
			n.followed++
		}
		switch {
		case line.Item.State == seam.InboxStateFailed:
			n.held++ // failed, or held while its conversation was archived
		case line.Send == nil: // nothing to send it with: shown for review, never failing the batch it would join
			item.State, item.Cause = seam.InboxStateFailed, inboxDeliveryUnknown
			n.held++
		case !listed[i]:
			item.State, item.Cause = seam.InboxStateFailed, inboxCauseArchived
			hold := replayQueueLine(item, line.Replay)
			hold.Item.State, hold.Item.Cause = item.State, item.Cause
			holds = append(holds, hold)
			n.held++
		default:
			item.State, item.Cause = seam.InboxStatePending, ""
		}
		if inboxIdentityTakenLocked(f, item.ItemID) || f.appending[item.ItemID].ItemID != "" {
			n.alreadyLive++
			continue
		}
		kind := string(item.Origin)
		var principal seam.OpaqueID
		if line.Replay != nil {
			kind, principal = line.Replay.Kind, line.Replay.Principal
			if item.State == seam.InboxStatePending {
				restoreInboxWake(f, item, line.Replay)
			}
		}
		f.bootInboxOrder[item.ItemID] = i + 1
		f.inbox[item.ItemID] = &inboxRecord{item: item, principal: principal, durable: q.holds(item.ItemID), replay: line.Replay}
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
		n.replayed++
		s.logInboxReoffered(item, kind, "queued_in", from, "state", item.State, "cause", item.Cause)
	}
	return n, holds
}

// conversationListed reports whether id has its transcript in the active
// folder, the conversation list. Only a transcript known to be absent is not
// listed.
func (s *Store) conversationListed(id seam.OpaqueID) bool {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return true
	}
	path, _, err := files.path(string(id))
	if err != nil {
		return true
	}
	_, err = os.Stat(path)
	return !errors.Is(err, os.ErrNotExist)
}

func restoreInboxWake(f *flightMemory, item seam.InboxItem, replay *inboxReplay) {
	if replay.Admission == nil || replay.Command == nil {
		return
	}
	wake, cmd := *replay.Admission, *replay.Command
	registerWorkOrigin(wake.WorkOriginID, wake.Producer, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator,
		operationID: wake.OperationID, target: wake.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input})
	f.wakes[item.ItemID] = &wakeRecord{admission: wake, command: cmd, queueSequence: wake.WakeSequence}
}

func (s *Store) logInboxReoffered(item seam.InboxItem, kind string, extra ...any) {
	s.log.Info("conversation.inbox.reoffered", append([]any{"module", "conversation", "receipt", true,
		"conversation_id", item.ConversationID, "producer_kind", kind, "item_id", item.ItemID,
		"queued_at", item.CreatedAt, "age_ms", time.Since(item.CreatedAt).Milliseconds()}, extra...)...)
}
