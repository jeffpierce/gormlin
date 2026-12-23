package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
// not hold is missing, and so is one the stop cut off in its turn, which the
// log holds as failed: it may have partly run.
func (s *Store) ReadRestoredInboxWake(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	// A deadline must not cut the restore short: it runs once for every item.
	if err := s.restoreInboxWakes(context.WithoutCancel(ctx), origin); err != nil {
		return seam.InboxDelivery{}, err
	}
	view, err := s.ReadInboxWake(ctx, producer, origin)
	if err == nil && view.Item.State == seam.InboxStateFailed && view.Item.OperationID == "" && inboxDeliveryUncertain(view.Item.Cause) {
		return seam.InboxDelivery{}, conversationMissing("inbox_item_missing")
	}
	return view, err
}
