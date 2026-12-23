package heartbeatruntime

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Release withdraws a run that is still queued, or marks one that is over as
// dealt with, which clears its reason and alert. It queues nothing and leaves
// every other run of the schedule alone.
func (s *Service) Release(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand) (seam.HeartbeatOccurrence, error) {
	trace := s.releaseTrace(cmd)
	unlock, lockErr := s.own(ctx)
	if lockErr != nil {
		return seam.HeartbeatOccurrence{}, lockErr
	}
	defer unlock()
	if cmd.CommandID == "" || cmd.OccurrenceID == "" {
		err := errors.New("heartbeat: release command is invalid")
		trace.refused("command_invalid", err)
		return seam.HeartbeatOccurrence{}, err
	}
	// Read shared inbox delivery once before opening the writer. StopWake
	// rechecks and removes only this pending wake item under the same writer.
	o, err := s.Store.ReadOccurrence(ctx, endpoint.PrincipalID, cmd.OccurrenceID)
	if err != nil {
		trace.refused("occurrence_read_failed", err)
		return seam.HeartbeatOccurrence{}, err
	}
	trace.observe(o)
	if o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased {
		return o, nil
	}
	if s.Store.RestoredOccurrence(endpoint.PrincipalID, o.OccurrenceID) {
		return s.releaseRestored(ctx, endpoint, cmd, o, trace)
	}
	// Nothing is left to stop in a run that is over, so what its inbox item
	// says now cannot refuse the release.
	ended := heartbeat.RunEnded(o)
	var actual *seam.Result
	var producer *conversation.WorkProducer
	if o.WakeOriginID != "" {
		producer, err = s.occurrenceProducer(s.Lifetime, o)
		if err != nil {
			// The wake stays pending: an unavailable producer is not a reason to
			// exclude an older wake and advance the cadence.
			trace.refused("producer_unavailable", err)
			return o, err
		}
		view, readErr := s.Conversations.ReadInboxWake(ctx, producer, o.WakeOriginID)
		if readErr != nil && !ended {
			trace.refused("inbox_read_failed", readErr)
			return o, readErr
		}
		actual = view.Result
		if actual != nil && actual.Outcome == seam.OutcomeInterrupted && !ended {
			err = errors.New("heartbeat: interrupted invocation requires recovery")
			trace.refused("interrupted_requires_recovery", err)
			return o, err
		}
		if view.Accepted != nil && view.Result == nil && !ended {
			err = errors.New("heartbeat: shared inbox batch is still active")
			trace.refused("shared_batch_active", err)
			return o, err
		}
	}
	o, err = s.Store.ReadOccurrence(ctx, endpoint.PrincipalID, cmd.OccurrenceID)
	if err != nil {
		trace.refused("occurrence_recheck_failed", err)
		return o, err
	}
	trace.observe(o)
	if actual != nil {
		resolution, ok := heartbeatResolution(actual.Outcome)
		if ok && actual.Outcome != seam.OutcomeCompleted {
			resolution = seam.HeartbeatResolutionOperatorReleased
		}
		if !ok || actual.ReceiptID == "" {
			err = errors.New("heartbeat: shared inbox batch has no settled receipt")
			trace.refused("result_receipt_missing", err)
			return o, err
		}
		reason := string(actual.Outcome)
		if resolution == seam.HeartbeatResolutionOperatorReleased {
			reason = "operator_terminal_release"
		}
		resolved, resolveErr := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, Resolution: resolution, ReferenceID: actual.ReceiptID, HoldReason: reason})
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, resolveErr
		}
		trace.released("settled_shared_batch", resolution, actual.ReceiptID, reason)
		return resolved, nil
	}
	if o.WakeOriginID != "" {
		var resolved seam.HeartbeatOccurrence
		var resolveErr error
		save := func(receipt seam.WakeStopReceipt) error {
			resolved, resolveErr = s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: receipt.ReceiptID, HoldReason: "wake_stopped"})
			return resolveErr
		}
		stop, stopErr := s.Conversations.StopWakeAfterSave(ctx, producer, seam.WakeStopCommand{CommandID: cmd.CommandID, WakeWorkOriginID: o.WakeOriginID, ProducerRevision: 1}, save)
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, resolveErr
		}
		stopped := stopErr == nil && stop.Disposition == "stopped" && stop.Stop != nil
		if !stopped && ended {
			return s.releaseEnded(ctx, endpoint, cmd, o, trace)
		}
		if stopErr != nil {
			trace.refused("wake_stop_rejected", stopErr)
			return o, stopErr
		}
		if !stopped {
			err = errors.New("heartbeat: wake was already admitted; release did not stop it")
			trace.refused("wake_already_admitted", err)
			return o, err
		}
		trace.withdrawn(stop)
		if resolved.OccurrenceID == "" { // replay of an earlier stop
			if err := save(*stop.Stop); err != nil {
				trace.refused("resolution_rejected", err)
				return o, err
			}
		}
		trace.released("wake_withdrawn", seam.HeartbeatResolutionOperatorReleased, stop.Stop.ReceiptID, "wake_stopped")
		return resolved, nil
	}
	return s.releaseEnded(ctx, endpoint, cmd, o, trace)
}

// releaseEnded marks a run with nothing left to withdraw as released.
func (s *Service) releaseEnded(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand, o seam.HeartbeatOccurrence, trace *releaseTrace) (seam.HeartbeatOccurrence, error) {
	if o.State != seam.HeartbeatOccurrenceHeld {
		err := errors.New("heartbeat: unadmitted occurrence is not held")
		trace.refused("unadmitted_not_held", err)
		return o, err
	}
	resolved, resolveErr := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: cmd.CommandID})
	if resolveErr != nil {
		trace.refused("resolution_rejected", resolveErr)
		return o, resolveErr
	}
	trace.released("held_occurrence", seam.HeartbeatResolutionOperatorReleased, cmd.CommandID, o.HoldReason)
	return resolved, nil
}
