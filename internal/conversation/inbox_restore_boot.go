package conversation

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestoreDurableInbox puts the items the inbox queue log holds open (queued,
// with no settle line) back in the inbox, in their arrival order, once per
// process and before the normal inbox activation enumerates pending owners.
// An item goes back pending on the conversation it was queued for, or on the
// one a committed rollover continued that conversation in (a crash can land
// between the rollover and the move of its queue). An item whose conversation
// is not in the list (archived) is held for review, failed with
// conversation_archived, and comes back with it. Only a log file that cannot
// be read is an error in the log; a torn last line is skipped. The first
// start with no queue log carries what earlier versions left waiting in the
// transcripts into it (inbox_queue_legacy.go).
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
	legacy := 0
	if read.absent {
		imported := s.importLegacyInbox(ctx, q)
		legacy = len(imported)
		lines = append(lines, imported...)
	}
	// Where each item goes is read before flight.mu is taken.
	targets := make([]seam.OpaqueID, len(lines))
	listed := make([]bool, len(lines))
	for i, line := range lines {
		targets[i] = s.rolloverTarget(ctx, line.Item.ConversationID)
		listed[i] = s.conversationListed(targets[i])
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored = true
	f.bootInboxOrder = make(map[seam.OpaqueID]int)
	var replayed, held, followed, alreadyLive int
	for i, line := range lines {
		item := *line.Item
		item.Send = line.Send
		if item.Send != nil {
			item.Send.ExpectedCredentialReference = line.Credential
		}
		item.OperationID, item.Boundary, item.Sequence = "", "", 0
		from := item.ConversationID
		if targets[i] != from {
			item.ConversationID = targets[i]
			followed++
		}
		switch {
		case !listed[i]:
			item.State, item.Cause = seam.InboxStateFailed, inboxCauseArchived
			held++
		case line.Item.State == seam.InboxStateFailed:
			held++ // held for review when its conversation was archived
		default:
			item.State, item.Cause = seam.InboxStatePending, ""
		}
		if inboxIdentityTakenLocked(f, item.ItemID) || f.appending[item.ItemID].ItemID != "" {
			alreadyLive++
			continue
		}
		kind := string(item.Origin)
		var principal seam.OpaqueID
		if line.Replay != nil {
			kind, principal = line.Replay.Kind, line.Replay.Principal
			restoreInboxWake(f, item, line.Replay)
		}
		item.ArrivalSequence = f.nextInboxSequence()
		f.bootInboxOrder[item.ItemID] = i + 1
		f.inbox[item.ItemID] = &inboxRecord{item: item, principal: principal, durable: true, replay: line.Replay}
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
		replayed++
		s.logInboxReoffered(item, kind, "queued_in", from, "state", item.State, "cause", item.Cause)
	}
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "replayed", replayed,
		"held_for_review", held, "followed_rollover", followed, "legacy_imported", legacy, "settled", read.settled,
		"already_live", alreadyLive, "skipped_lines", read.skipped, "lines", read.lines, "bytes_read", read.bytes,
		"read_ms", read.elapsed.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return nil
}

// rolloverTarget is the conversation a pending item of id is delivered in:
// id, or the end of the rollover chain leaving it, the way the inbox pump
// follows it before it selects items (message/context_inbox.go).
func (s *Store) rolloverTarget(ctx context.Context, id seam.OpaqueID) seam.OpaqueID {
	seen := map[seam.OpaqueID]bool{id: true}
	for {
		rollover, err := s.ReadContextSuccessor(ctx, id)
		if err != nil || rollover.CommandID == "" || rollover.Successor == nil || seen[rollover.Successor.ConversationID] {
			return id
		}
		id = rollover.Successor.ConversationID
		seen[id] = true
	}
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
