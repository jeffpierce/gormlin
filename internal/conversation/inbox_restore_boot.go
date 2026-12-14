package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestoreDurableInbox puts the items the inbox queue log holds open (queued,
// with no settle line) back in the inbox as pending, in their arrival order,
// once per process and before the normal inbox activation enumerates pending
// owners. Only a log file that cannot be read is an error in the log; a torn
// last line is skipped.
func (s *Store) RestoreDurableInbox(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restored {
		return nil
	}
	started := time.Now()
	q, err := s.inboxQueue()
	if err != nil {
		return err
	}
	lines, read := q.takeReplay()
	f.restored = true
	if read.err != nil {
		s.log.Error("conversation.inbox.queue_read_failed", "module", "conversation", "path", q.path, "cause", read.err.Error(),
			"effect", "messages queued before this start are not put back; the file is kept as it is")
	}
	if read.compactErr != nil {
		s.log.Warn("conversation.inbox.queue_compact_failed", "module", "conversation", "path", q.path, "cause", read.compactErr.Error(),
			"effect", "the settled lines stay in the file; the open ones are still put back")
	}
	f.bootInboxOrder = make(map[seam.OpaqueID]int)
	var replayed, alreadyLive int
	for i, line := range lines {
		item := *line.Item
		item.Send = line.Send
		if item.Send != nil {
			item.Send.ExpectedCredentialReference = line.Credential
		}
		item.State, item.Cause = seam.InboxStatePending, ""
		item.OperationID, item.Boundary, item.Sequence = "", "", 0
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
		s.logInboxReoffered(item, kind)
	}
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "replayed", replayed,
		"settled", read.settled, "already_live", alreadyLive, "skipped_lines", read.skipped, "lines", read.lines,
		"bytes_read", read.bytes, "read_ms", read.elapsed.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds(), "path", q.path)
	return nil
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

func (s *Store) logInboxReoffered(item seam.InboxItem, kind string) {
	s.log.Info("conversation.inbox.reoffered", "module", "conversation", "receipt", true,
		"conversation_id", item.ConversationID, "producer_kind", kind, "item_id", item.ItemID,
		"queued_at", item.CreatedAt, "age_ms", time.Since(item.CreatedAt).Milliseconds())
}
