package heartbeatruntime

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Release(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand) (seam.HeartbeatOccurrence, error) {
	trace := s.releaseTrace(cmd)
	unlock, lockErr := s.own(ctx)
	if lockErr != nil {
		return seam.HeartbeatOccurrence{}, lockErr
	}
	defer unlock()
	if cmd.CommandID == "" || cmd.OccurrenceID == "" || cmd.ExpectedResolutionRevision < 0 {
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
	if restarted, exact := s.Store.RestartProvenance(endpoint.PrincipalID, o.OccurrenceID); restarted {
		return s.releaseRestarted(ctx, endpoint, cmd, o, exact, trace)
	}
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
		if readErr != nil {
			trace.refused("inbox_read_failed", readErr)
			return o, readErr
		}
		actual = view.Result
		if actual != nil && actual.Outcome == seam.OutcomeInterrupted {
			err = errors.New("heartbeat: interrupted invocation requires recovery")
			trace.refused("interrupted_requires_recovery", err)
			return o, err
		}
		if view.Accepted != nil && view.Result == nil {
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
		if actual.Outcome == seam.OutcomeFailed || actual.Outcome == seam.OutcomeCancelled {
			resolution = seam.HeartbeatResolutionOperatorReleased
			ok = true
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
		resolved, resolveErr := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: resolution, ReferenceID: actual.ReceiptID, HoldReason: reason})
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, resolveErr
		}
		trace.released("settled_shared_batch", resolution, actual.ReceiptID, reason)
		return resolved, nil
	}
	if o.WakeOriginID != "" {
		stop, stopErr := s.Conversations.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: cmd.CommandID, WakeWorkOriginID: o.WakeOriginID, ProducerRevision: 1})
		if stopErr != nil {
			trace.refused("wake_stop_rejected", stopErr)
			return o, stopErr
		}
		if stop.Disposition != "stopped" || stop.Stop == nil {
			err = errors.New("heartbeat: wake was already admitted; release did not stop it")
			trace.refused("wake_already_admitted", err)
			return o, err
		}
		trace.withdrawn(stop)
		resolved, resolveErr := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: stop.Stop.ReceiptID, HoldReason: "wake_stopped"})
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, resolveErr
		}
		trace.released("wake_withdrawn", seam.HeartbeatResolutionOperatorReleased, stop.Stop.ReceiptID, "wake_stopped")
		return resolved, nil
	}
	if o.State != seam.HeartbeatOccurrenceHeld {
		err = errors.New("heartbeat: unadmitted occurrence is not held")
		trace.refused("unadmitted_not_held", err)
		return o, err
	}
	resolved, resolveErr := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: cmd.CommandID})
	if resolveErr != nil {
		trace.refused("resolution_rejected", resolveErr)
		return o, resolveErr
	}
	trace.released("held_occurrence", seam.HeartbeatResolutionOperatorReleased, cmd.CommandID, o.HoldReason)
	return resolved, nil
}
