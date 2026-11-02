package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Update(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleUpdate) (seam.HeartbeatSchedule, error) {
	// A plain pause must still work if the saved Palace definition is held.
	// Read before the writer only to decide whether preparation is needed;
	// Update and the comparison below recheck the schedule under the writer.
	before, err := s.Store.Read(ctx, endpoint.PrincipalID, cmd.ScheduleID)
	if err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	pausing := !cmd.Enabled && sameScheduleTarget(before, cmd)
	{
		current := cmd
		var prepared *config.PreparedStandingAgent
		if pausing {
			current.ExpectedConfigRevision = before.ExpectedConfigRevision
		} else {
			snapshot, ready, route, e := s.scheduleChoice(ctx, cmd.StandingAgentID, cmd.RouteModel)
			if e != nil {
				return seam.HeartbeatSchedule{}, e
			}
			current.ExpectedConfigRevision, current.RouteModel, prepared = snapshot.Revision, route, ready
		}
		existing, e := s.Store.ReadSchedule(ctx, endpoint.PrincipalID, cmd.ScheduleID)
		if e != nil {
			return seam.HeartbeatSchedule{}, e
		}
		if !pausing {
			// Qualify before saving: a refused target must leave the schedule as it was.
			qualify := s.qualifySchedule
			if existing.StandingAgentID == current.StandingAgentID && existing.Destination.ConversationID == current.Destination.ConversationID {
				qualify = s.qualifyTarget
			}
			if e = qualify(ctx, prepared, current.StandingAgentID, current.Destination, current.ExpectedConfigRevision); e != nil {
				s.Logger.Info("heartbeat.update_refused", "module", "heartbeat", "receipt", true, "schedule_id", cmd.ScheduleID, "cause", e.Error())
				return seam.HeartbeatSchedule{}, e
			}
		}
		return s.Store.Update(ctx, endpoint.PrincipalID, current)
	}
}

func (s *Service) Delete(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleDelete) error {
	return s.Store.Delete(ctx, endpoint.PrincipalID, cmd)
}

func (s *Service) PauseAll(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.HeartbeatBulkResult, error) {
	return s.Store.PauseAll(ctx, endpoint.PrincipalID)
}

func (s *Service) ResumeAll(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.HeartbeatBulkResult, error) {
	return s.Store.ResumeAll(ctx, endpoint.PrincipalID)
}

func sameScheduleTarget(existing seam.HeartbeatSchedule, cmd seam.HeartbeatScheduleUpdate) bool {
	return existing.StandingAgentID == cmd.StandingAgentID && sameCoordinate(existing.Destination, cmd.Destination) && sameBinding(existing.Binding, cmd.Binding) && sameRouteModel(existing.RouteModel, cmd.RouteModel)
}

func sameRouteModel(a, b *seam.RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameBinding(a, b seam.WorkBindingIntent) bool {
	return a.ModelBindingID == b.ModelBindingID && a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID && a.RouteTypeID == b.RouteTypeID && a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode && a.CredentialReferenceID == b.CredentialReferenceID && a.CredentialSourceID == b.CredentialSourceID && a.BillingLaneID == b.BillingLaneID
}

func (s *Service) List(ctx context.Context, endpoint seam.SurfaceEndpoint, cursor string, limit int) (seam.HeartbeatSchedulePage, error) {
	return s.Store.List(ctx, endpoint.PrincipalID, cursor, limit)
}

func (s *Service) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	return s.Store.Read(ctx, endpoint.PrincipalID, scheduleID)
}

func (s *Service) Occurrences(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID, cursor string, limit int) (seam.HeartbeatOccurrencePage, error) {
	page, err := s.Store.ListOccurrences(ctx, endpoint.PrincipalID, scheduleID, cursor, limit)
	if err != nil {
		return seam.HeartbeatOccurrencePage{}, err
	}
	for i := range page.Occurrences {
		occurrence := page.Occurrences[i]
		if occurrence.Resolution == "" {
			occurrence.Execution = s.observeOccurrenceExecution(ctx, occurrence)
		}
		page.Occurrences[i] = occurrence
	}
	return page, nil
}

func (s *Service) Release(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand) (seam.HeartbeatOccurrence, error) {
	trace := s.releaseTrace(cmd)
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

var _ seam.HeartbeatControl = (*Service)(nil)
