package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishInboxControl mirrors an inbox item's delivery state onto the live
// control command that created it. The caller holds f.mu.
func (s *Store) finishInboxControl(item seam.InboxItem, dispatchedAt *time.Time) {
	f := s.flight()
	rec, ok := f.live[item.ItemID]
	if !ok {
		return
	}
	command := rec.cmd
	state := seam.LiveControlQueued
	result := seam.LiveControlResult{Target: command.Target, Reason: "conversation_inbox_" + string(item.State), FinishedAt: time.Now().UTC()}
	switch item.State {
	case "delivered":
		state = seam.LiveControlDelivered
		result.RequestHandedOff = true
	case "failed":
		state = seam.LiveControlRefused
		result.NoEffect = !inboxDeliveryUncertain(item.Cause)
		if !result.NoEffect {
			state = seam.LiveControlInterrupted
		}
		result.Reason = item.Cause
	case "removed":
		state = seam.LiveControlRefused
		result.NoEffect = !inboxDeliveryUncertain(item.Cause)
		if !result.NoEffect {
			state = seam.LiveControlInterrupted
			result.Reason = "inbox_dismissed_handoff_unconfirmed"
		}
	case "pending":
	default:
		return
	}
	result.State = state
	var attempt seam.OpaqueID
	if r := f.inbox[item.ItemID]; r != nil {
		attempt = r.attempt
	}
	result.SteerDelivery = &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, QueuedAt: item.CreatedAt, Boundary: item.Boundary, DeliveryUsageAttemptID: attempt}
	if command.Result != nil { // what the steer did stays on its receipt
		result.Disposition, result.WithdrawnHold = command.Result.Disposition, command.Result.WithdrawnHold
		result.MovedJobIDs = command.Result.MovedJobIDs
		result.LocalCancellationRequested = command.Result.LocalCancellationRequested
	}
	if command.Result != nil && command.Result.SteerDelivery != nil {
		old := command.Result.SteerDelivery
		result.SteerDelivery.QueueSequence = old.QueueSequence
		result.SteerDelivery.DeliveryInvocationID = old.DeliveryInvocationID
		result.SteerDelivery.SourceUsageAttemptID = old.SourceUsageAttemptID
		if result.SteerDelivery.Boundary == "" {
			result.SteerDelivery.Boundary = old.Boundary
		}
		if !old.HandedAt.IsZero() {
			result.SteerDelivery.HandedAt = old.HandedAt
			result.RequestHandedOff = true
			result.NoEffect = false
		}
	}
	if result.RequestHandedOff && result.SteerDelivery.HandedAt.IsZero() {
		result.SteerDelivery.HandedAt = result.FinishedAt
		if dispatchedAt != nil {
			result.SteerDelivery.HandedAt = *dispatchedAt
		}
	}
	previous := command.State
	command.State, command.Result, command.UpdatedAt = state, &result, result.FinishedAt
	rec.cmd = command
	rec.addTransition(command, previous, state, result.Reason, &result)
	s.log.Info("conversation.live_control.inbox_mirrored", "module", "conversation", "command_id", command.CommandID, "item_id", item.ItemID,
		"from_state", previous, "to_state", state, "reason", result.Reason)
}

func inboxDeliveryUncertain(cause string) bool {
	return cause == "provider_handoff_unconfirmed" || cause == "host_interrupted_delivery_unknown"
}
