package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestoreDurableInbox puts the items the inbox queue log holds open (queued,
// with no settle line) back in the inbox, once per process and before the
// normal inbox activation enumerates pending owners. They go back in the
// order they first arrived: each queued line carries its item's arrival
// sequence, which follows the clock (nextInboxSequence), so the order does not
// depend on which of two concurrent writers reached the file first, and no
// delivery starts before this restore ran (awaitInboxRestore), nor is a
// redelivered Discord event looked for (awaitDiscordRestore). A pending
// item goes back on the conversation it was queued for, or on the one a
// committed rollover continued that conversation in (a crash can land between
// the rollover and the move of its queue), as a live rollover moves only
// pending items. A failed item comes back failed, for review, on the
// conversation it was failed in. A pending item whose conversation is archived
// is held for review, failed with conversation_archived, and the log is told
// so, so it stays held after the conversation comes back. An item whose
// conversation is known to have no transcript at all, active or archived
// (deleted before this restore ran), is settled as conversation_deleted, as a
// delete settles the items it finds in memory; one an unlisted archive folder
// may hold is held as archived (conversationPlaceOf). Goal and job wakes are
// put back by their owners, never from the log. Only a log file that cannot be read is an error:
// the read logs it with the path and cause as a retried failure (INFO, one
// WARN when it keeps failing, a recovered receipt when a read works:
// inbox_queue_read_log.go), it is returned as an InboxQueueReadError, so the
// executor's retry adds no line of its own above DEBUG, and the inbox is not marked put
// back, so the next call (the work executor's retry, an archive check, a
// delete) reads the file again; a delivery waits for the first try only. A
// torn last line is skipped. A plain wake is in this log; only a merge or goal
// wake is restored by its own source owner and skipped here.
func (s *Store) RestoreDurableInbox(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f := s.flight()
	f.restoreMu.Lock()
	defer f.restoreMu.Unlock()
	defer func() { // tried, whatever came of it: awaitInboxRestore waits no more
		f.mu.Lock()
		f.restoreTried = true
		f.mu.Unlock()
	}()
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
		s.log.Info("conversation.inbox.restore_failed", "module", "conversation", "path", q.path, "cause", read.err.Error(),
			"bytes_read", read.bytes, "lines", read.lines, "skipped_lines", read.skipped,
			"effect", "items still in the queue log are not put back yet; input already in memory still activates and the next restore reads the log again")
		return &InboxQueueReadError{Err: read.err}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Item.ArrivalSequence < lines[j].Item.ArrivalSequence })
	// The conversation each item goes on is read before flight.mu is taken;
	// whether that conversation is listed, archived or gone is read under it
	// (replayInbox).
	targets := make([]seam.OpaqueID, len(lines))
	for i, line := range lines {
		targets[i] = line.Item.ConversationID
		if line.Item.State != seam.InboxStateFailed {
			targets[i] = s.rolloverTarget(ctx, targets[i])
		}
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	n, holds, deleted := s.replayInbox(ctx, f, q, lines, targets)
	// Held because its conversation is archived: the log says so, so the
	// message stays held for review after the conversation comes back.
	holdArchivedInbox(s.homes, holds)
	s.settleInboxQueued(deleted, inboxCauseDeleted)
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "replayed", n.replayed,
		"held_for_review", n.held, "followed_rollover", n.followed, "settled", read.settled, "conversation_deleted", len(deleted),
		"source_owned", n.sourceOwned, "already_live", n.alreadyLive, "skipped_lines", read.skipped, "lines", read.lines, "bytes_read", read.bytes,
		"read_ms", read.elapsed.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return nil
}

type inboxReplayCounts struct{ replayed, held, followed, alreadyLive, sourceOwned int }

// replayInbox puts the lines, in arrival order, into the inbox under
// flight.mu and returns the hold lines to write for items whose conversation
// is archived and the items to settle because their conversation is deleted.
//
// Where each conversation's transcript is (conversationPlaceOf) is read under
// flight.mu, in the same hold as the insert. Archive and delete move or
// remove the transcript first and then take the conversation's items out of
// memory under flight.mu (dropFlightMemory), so an archive that finishes while
// this runs either moved the transcript before the look here (the item is
// held for review) or finds the item in memory afterwards and holds it
// itself; a delete likewise settles it either way. No item lands pending on a
// conversation archived or deleted after it was looked at.
func (s *Store) replayInbox(ctx context.Context, f *flightMemory, q *inboxQueueLog, lines []inboxQueueLine, targets []seam.OpaqueID) (inboxReplayCounts, []inboxQueueLine, []seam.InboxItem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored = true
	f.bootInboxOrder = make(map[seam.OpaqueID]int)
	var n inboxReplayCounts
	var holds []inboxQueueLine
	var deleted []seam.InboxItem
	for i, line := range lines {
		f.inboxSeq = max(f.inboxSeq, line.Item.ArrivalSequence)
		if line.Replay != nil && line.Replay.SourceOwned {
			n.sourceOwned++ // its merge or goal owner puts it back, or withdrew it
			continue
		}
		place := s.conversationPlaceOf(targets[i])
		if place == placeGone {
			deleted = append(deleted, *line.Item)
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
		case place == placeArchived:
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
		if item.State == seam.InboxStateFailed {
			s.log.Info("conversation.inbox.held_for_review", "module", "conversation", "receipt", true, "conversation_id", item.ConversationID,
				"producer_kind", kind, "item_id", item.ItemID, "queued_at", item.CreatedAt, "queued_in", from, "cause", item.Cause)
		} else {
			s.logInboxReoffered(item, kind, "queued_in", from)
		}
	}
	return n, holds, deleted
}

// inboxCauseDeleted settles a queued item whose conversation was deleted.
const inboxCauseDeleted = "conversation_deleted"

// conversationPlace is where a conversation's transcript is.
type conversationPlace int

const (
	placeListed   conversationPlace = iota // the active folder: the conversation list
	placeArchived                          // the archive
	placeGone                              // neither: the conversation was deleted
)

// awaitInboxRestore runs the boot restore first when none has run yet, so no
// turn start, tool-round batch or steer takes from the inbox before the queue
// log's waiting items are back in it: a message sent since the start cannot go
// ahead of an older one still in the log. A restore that failed
// counts as run, so a broken log never holds up what is in memory; the read
// logs its own failure and the work executor tries the restore again.
func (s *Store) awaitInboxRestore(ctx context.Context) {
	f := s.flight()
	f.mu.Lock()
	tried := f.restoreTried
	f.mu.Unlock()
	if tried {
		return
	}
	if err := s.RestoreDurableInbox(ctx); err != nil {
		s.log.Info("conversation.inbox.delivered_without_restore", "module", "conversation", "cause", err.Error(),
			"effect", "the inbox in memory is delivered; items still in the queue log come back when a restore reads it")
	}
}

// awaitDiscordRestore puts the inbox queue log back in memory before a
// redelivered Discord event of an earlier run is looked for
// (SubmitDiscordInbox). The log holds the event's message as it is now,
// edited or moved to a rollover successor, so the redelivery is answered with
// that item and never admitted again over it. A log that cannot be read
// refuses the redelivery: the message stays in the log and comes back with
// the restore that reads it.
func (s *Store) awaitDiscordRestore(ctx context.Context, admission seam.DiscordInboxAdmission, source discordSource) error {
	if !source.rebuilt {
		return nil
	}
	if err := s.RestoreDurableInbox(ctx); err != nil {
		s.log.Info("conversation.discord.redelivery_waits_for_restore", "module", "conversation", "event_id", admission.Source.EventID,
			"item_id", source.item, "conversation_id", source.conversation, "cause", err.Error(),
			"effect", "the redelivered event is refused; its message comes back when the inbox queue log is read")
		return fmt.Errorf("conversation: a redelivered Discord event waits for the inbox queue log: %w", err)
	}
	return nil
}

// conversationPlaceOf says where id's transcript is; replayInbox calls it with
// flight.mu held. A check that fails counts as the nearer place: an active
// path that cannot be checked is listed, an archive path that cannot be
// checked is archived. The conversation is gone only when its transcript is
// known to be in neither folder. When the archive's month index could not
// list every month folder, the transcript may be in one it missed, so the
// conversation counts as archived: its message is held for review, never
// settled as deleted.
func (s *Store) conversationPlaceOf(id seam.OpaqueID) conversationPlace {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return placeListed
	}
	path, _, err := files.path(string(id))
	if err != nil {
		return placeListed
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return placeListed
	}
	archive, err := files.archivePath(string(id))
	if err != nil {
		return placeArchived
	}
	if plain, gz, err := archivedForms(archive); err != nil || plain || gz {
		return placeArchived
	}
	if gap := archiveIndexGap(files.archiveRoot()); gap != "" {
		s.log.Info("conversation.inbox.place_unknown", "module", "conversation", "conversation_id", id, "cause", gap,
			"effect", "its saved message is held for review, not settled as deleted")
		return placeArchived
	}
	return placeGone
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
