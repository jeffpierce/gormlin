package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func checkWakeStopCommand(command seam.WakeStopCommand) error {
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(command.WakeWorkOriginID), 512) || command.ProducerRevision <= 0 {
		return admissionProtocol("wake_stop_shape", "The wake stop command is invalid.")
	}
	return nil
}

// ownedWake returns the wake this producer admitted; f.mu is held.
func (f *flightMemory) ownedWake(producer *WorkProducer, origin seam.OpaqueID) (*wakeRecord, error) {
	w := f.wakes[origin]
	if w == nil {
		return nil, conversationMissing("work_origin_missing")
	}
	return w, nil
}

// wakeStopSnapshot is encoded while flight.mu is held, so nested mutable item
// fields are copied before an external validator is allowed to run.
func wakeStopSnapshot(w *wakeRecord, r *inboxRecord) ([]byte, error) {
	return json.Marshal(struct {
		Admission seam.WakeAdmission
		Sequence  int64
		Inbox     *inboxRecordSnapshot
	}{w.admission, w.queueSequence, snapshotInboxRecord(r)})
}

// StopWake withdraws a still-pending wake. A wake whose delivery began is reported as already admitted.
func (s *Store) StopWake(ctx context.Context, producer *WorkProducer, command seam.WakeStopCommand) (out seam.WakeStopReply, err error) {
	return s.StopWakeAfterSave(ctx, producer, command, nil)
}

// StopWakeAfterSave lets the schedule owner save its release against the exact
// stop receipt after the last delivery check, before withdrawal. save runs under
// flight.mu and must not call back into conversation. A replay returns the
// original receipt without calling save again.
func (s *Store) StopWakeAfterSave(ctx context.Context, producer *WorkProducer, command seam.WakeStopCommand, save func(seam.WakeStopReceipt) error) (out seam.WakeStopReply, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if s == nil {
		return out, admissionProtocol("store_unavailable", "The wake stop store is unavailable.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if err = checkWakeStopCommand(command); err != nil {
		return out, err
	}
	body, err := json.Marshal(command)
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return out, admissionProtocol("wake_stop_bounds", "The wake stop command exceeds its bound.")
	}
	f := s.flight()
	var w *wakeRecord
	var r *inboxRecord
	for {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		f.mu.Lock()
		w, err = f.ownedWake(producer, command.WakeWorkOriginID)
		if err != nil {
			f.mu.Unlock()
			return out, err
		}
		if w.stop != nil {
			saved := *w.stop
			f.mu.Unlock()
			return seam.WakeStopReply{Disposition: "stopped", Stop: &saved}, nil
		}
		observed := w
		observedInbox := f.inbox[command.WakeWorkOriginID]
		snapshot, snapshotErr := wakeStopSnapshot(w, observedInbox)
		f.mu.Unlock()
		if snapshotErr != nil {
			return out, snapshotErr
		}
		// The host-supplied validator may reenter inbox owners. Validate without
		// flight.mu, then recheck the same wake and item before mutating either.
		if err = qualifyChildStopProducer(ctx, producer, command.ProducerRevision); err != nil {
			return out, err
		}
		f.mu.Lock()
		w, err = f.ownedWake(producer, command.WakeWorkOriginID)
		if err != nil {
			f.mu.Unlock()
			return out, err
		}
		if w.stop != nil {
			saved := *w.stop
			f.mu.Unlock()
			return seam.WakeStopReply{Disposition: "stopped", Stop: &saved}, nil
		}
		currentInbox := f.inbox[command.WakeWorkOriginID]
		current, snapshotErr := wakeStopSnapshot(w, currentInbox)
		if snapshotErr != nil {
			f.mu.Unlock()
			return out, snapshotErr
		}
		if w != observed || currentInbox != observedInbox || !bytes.Equal(snapshot, current) {
			f.mu.Unlock()
			continue
		}
		if err = ctx.Err(); err == nil {
			err = producer.validFor(s)
		}
		if err != nil {
			f.mu.Unlock()
			return out, err
		}
		r = f.inbox[command.WakeWorkOriginID]
		break
	}
	defer f.mu.Unlock()
	if r == nil {
		return out, conversationMissing("wake_pending_missing")
	}
	if w.stopping != nil {
		return s.settleWakeStop(ctx, f, w, r, r.item, flushNotifications)
	}
	if r.rehome != nil {
		return out, inboxRehomeStatus(r.rehome)
	}
	if r.claim != nil && inboxClaimStuck(r.claim) {
		s.releaseStuckInboxClaimLocked(ctx, f, r.claim)
	}
	item := r.item
	// A wake whose delivery began, or whose provider handoff was never confirmed,
	// may already have reached the model: it is reported as already admitted and
	// is not withdrawn or sent again.
	if (item.State != "pending" && item.State != "failed" && item.State != "removed") || item.OperationID != "" || item.Cause == "provider_handoff_unconfirmed" {
		s.log.Info("conversation.wake.stop_refused", "module", "conversation", "work_origin_id", command.WakeWorkOriginID, "state", item.State, "reason", "already_admitted")
		return seam.WakeStopReply{Disposition: "already_admitted"}, nil
	}
	receipt := seam.WakeStopReceipt{SchemaVersion: seam.WakeStopSchema, StopID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Command: command, Producer: producer.identity, Destination: w.admission.Destination, Outcome: seam.OutcomeCancelled, CreatedAt: time.Now().UTC()}
	if save != nil {
		if err := save(receipt); err != nil {
			return out, err
		}
	}
	// Publish against the exact record. An edit or pre-exposure claim already
	// writing must recheck its original item before publishing its result.
	r.item.State, r.item.Cause, r.item.Revision = "removed", "source_withdrawn", r.item.Revision+1
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(r.item.ConversationID), 0)
	s.log.Info("conversation.wake.withdrawn", "module", "conversation", "work_origin_id", item.ItemID,
		"conversation_id", item.ConversationID, "stop_id", receipt.StopID, "from_state", item.State, "during_mutation", r.mutating)
	if item.Origin == "goal" || item.Origin == "job" {
		w.stopping = &wakeStopWrite{receipt: receipt}
		return s.settleWakeStop(ctx, f, w, r, item, flushNotifications)
	}
	w.stop = &receipt
	s.log.Info("conversation.wake.stopped", "module", "conversation", "work_origin_id", command.WakeWorkOriginID, "from_state", item.State, "stop_id", receipt.StopID)
	// Withdrawn: a restart does not offer it again. The deferred unlock needs
	// the lock held on return.
	withdrawn := r.item
	f.mu.Unlock()
	s.settleInboxQueued([]seam.InboxItem{withdrawn}, "source_withdrawn")
	f.mu.Lock()
	return seam.WakeStopReply{Disposition: "stopped", Stop: &receipt}, nil
}

func (s *Store) ReadWakeStop(_ context.Context, producer *WorkProducer, origin seam.OpaqueID) (*seam.WakeStopReceipt, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	w, err := f.ownedWake(producer, origin)
	if err != nil {
		return nil, err
	}
	if w.stop == nil {
		return nil, nil
	}
	saved := *w.stop
	return &saved, nil
}
