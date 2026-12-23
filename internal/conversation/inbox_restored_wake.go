package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WakeGoneAtRestart is the cause type of a wake an earlier process queued that
// the saved inbox no longer offers: a turn had taken it, so it may have partly
// run, or the log was emptied since.
const WakeGoneAtRestart = "inbox_item_gone_at_restart"

// restoreInboxWakes puts back what the inbox queue log holds. An error says
// that whether a wake is in it is unknown.
func (s *Store) restoreInboxWakes(ctx context.Context, origin seam.OpaqueID) error {
	var unread *InboxQueueReadError
	if err := s.RestoreDurableInbox(ctx); errors.As(err, &unread) {
		return err
	} else if ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		// Its wakes are back; only job results in it wait for their own retry.
		s.log.Debug("conversation.wake.restore_partial", "module", "conversation", "wake", origin, "cause", err.Error())
	}
	return nil
}

// ReadRestoredInboxWake is ReadInboxWake for a wake an earlier process queued.
// The saved inbox is put back first, whoever asks first after a start; while it
// cannot be read the error says so, never that the wake is gone. A wake it does
// not hold is reported as the log settled it: taken back (removed), or missing
// because its conversation was deleted or, for any other end, WakeGoneAtRestart.
// So is one the stop itself cut off in its turn, which the log holds as failed.
func (s *Store) ReadRestoredInboxWake(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	// A deadline must not cut the restore short: it runs once for every item.
	if err := s.restoreInboxWakes(context.WithoutCancel(ctx), origin); err != nil {
		return seam.InboxDelivery{}, err
	}
	view, err := s.ReadInboxWake(ctx, producer, origin)
	if item := view.Item; err == nil && item.State == seam.InboxStateFailed && item.OperationID == "" &&
		(inboxDeliveryUncertain(item.Cause) || item.Cause == "cancelled_before_handoff") {
		s.log.Debug("conversation.wake.gone_at_restart", "module", "conversation", "work_origin_id", origin, "delivery_cause", item.Cause)
		return seam.InboxDelivery{}, conversationMissing(WakeGoneAtRestart)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "work_origin_missing" {
		return view, err
	}
	q, err := s.inboxQueue()
	if err != nil {
		return seam.InboxDelivery{}, err
	}
	cause := q.settledBefore(origin)
	s.log.Debug("conversation.wake.gone_at_restart", "module", "conversation", "work_origin_id", origin, "settle_cause", cause)
	switch cause {
	case string(seam.InboxStateRemoved), string(seam.InboxStateCancelled), "stopped", "source_withdrawn":
		return seam.InboxDelivery{Item: seam.InboxItem{ItemID: origin, State: seam.InboxStateRemoved, Cause: cause}}, nil
	case inboxCauseDeleted:
		return seam.InboxDelivery{}, conversationMissing("inbox_item_missing")
	}
	return seam.InboxDelivery{}, conversationMissing(WakeGoneAtRestart)
}

// settledBefore is the cause of the settle line the file held for item at its
// first read, or that the boot restore gave it; empty when there was none.
func (q *inboxQueueLog) settledBefore(item seam.OpaqueID) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.ends[item]
}

func (q *inboxQueueLog) noteEnds(items []seam.InboxItem, cause string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, item := range items {
		q.ends[item.ItemID] = cause
	}
}
