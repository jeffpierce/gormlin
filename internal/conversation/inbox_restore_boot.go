package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestoreDurableInbox publishes the restart dispositions once, before the
// normal inbox activation enumerates pending owners.
func (s *Store) RestoreDurableInbox(ctx context.Context) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	done := f.restored
	f.mu.Unlock()
	if done {
		return nil
	}
	started := time.Now()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	rows, scanned, failed, err := files.scanInboxRestore(ctx, false)
	if err != nil {
		return err
	}
	archive, archiveErr := files.archiveView()
	if archiveErr == nil {
		var archived []restoredInboxItem
		var archiveScanned, archiveFailed int
		archived, archiveScanned, archiveFailed, archiveErr = archive.scanInboxRestore(ctx, true)
		rows = append(rows, archived...)
		scanned, failed = scanned+archiveScanned, failed+archiveFailed
	}
	files.notePass("inbox", started, scanned)
	if archiveErr != nil {
		s.log.Warn("conversation.inbox.archive_scan_failed", "module", "conversation", "cause", archiveErr.Error())
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	copies := make(map[seam.OpaqueID]int)
	for _, row := range rows {
		copies[row.item.ItemID]++
	}
	review := make(map[string]int)
	var reoffered, sourceOwned, alreadyLive int
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restored {
		return archiveErr
	}
	f.restored = true
	f.bootInboxOrder = make(map[seam.OpaqueID]int)
	for i, row := range rows {
		item, replay := row.item, row.replay
		if copies[item.ItemID] == 1 && item.State == seam.InboxStatePending {
			f.bootInboxOrder[item.ItemID] = i + 1
		}
		if replay != nil && replay.SourceOwned {
			sourceOwned++
			if item.State == seam.InboxStateFailed {
				review[item.Cause]++
				s.log.Info("conversation.inbox.review_only", "module", "conversation", "receipt", true,
					"conversation_id", item.ConversationID, "producer_kind", replay.Kind, "item_id", item.ItemID, "cause", item.Cause)
			}
			continue
		}
		if inboxIdentityTakenLocked(f, item.ItemID) || f.appending[item.ItemID].ItemID != "" {
			alreadyLive++
			continue
		}
		if copies[item.ItemID] > 1 {
			item.State, item.Cause = seam.InboxStateFailed, "inbox_restore_duplicate_placement"
		}
		kind := string(item.Origin)
		var principal seam.OpaqueID
		if replay != nil {
			kind, principal = replay.Kind, replay.Principal
			if item.State == seam.InboxStatePending {
				restoreInboxWake(f, item, replay)
			}
		}
		item.ArrivalSequence = f.nextInboxSequence()
		f.inbox[item.ItemID] = &inboxRecord{item: item, principal: principal, durable: item.Cause != "conversation_archived", replay: replay}
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
		if item.State == seam.InboxStatePending {
			reoffered++
			s.logInboxReoffered(item, kind)
		} else {
			review[item.Cause]++
			s.log.Info("conversation.inbox.review_only", "module", "conversation", "receipt", true,
				"conversation_id", item.ConversationID, "producer_kind", kind, "item_id", item.ItemID, "cause", item.Cause)
		}
	}
	s.log.Info("conversation.inbox.restored", "module", "conversation", "receipt", true, "reoffered", reoffered,
		"review_only", countTotal(review), "review_only_by_cause", countText(review), "source_owned", sourceOwned,
		"already_live", alreadyLive, "files_scanned", scanned, "failed_files", failed, "elapsed_ms", time.Since(started).Milliseconds())
	return archiveErr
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
