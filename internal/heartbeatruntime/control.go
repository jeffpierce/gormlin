package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) endpointAllowed(endpoint seam.SurfaceEndpoint) error {
	if endpoint != s.Endpoint {
		return errors.New("heartbeat: endpoint generation or principal mismatch")
	}
	return nil
}

func (s *Service) Update(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleUpdate) (seam.HeartbeatSchedule, bool, error) {
	if err := s.endpointAllowed(endpoint); err != nil {
		return seam.HeartbeatSchedule{}, false, err
	}
	// A plain pause must still work if the saved Palace definition is held.
	// Read before the writer only to decide whether preparation is needed;
	// UpdateTx and the comparison below recheck the schedule under the writer.
	before, err := s.Store.Read(ctx, endpoint.PrincipalID, cmd.ScheduleID)
	if err != nil {
		return seam.HeartbeatSchedule{}, false, err
	}
	pausing := !cmd.Enabled && sameScheduleTarget(before, cmd)
	for attempt := 0; attempt < 3; attempt++ {
		current := cmd
		var prepared *config.PreparedStandingAgent
		if pausing {
			current.ExpectedConfigRevision = before.ExpectedConfigRevision
		} else {
			snapshot, ready, route, e := s.scheduleChoice(ctx, cmd.StandingAgentID, cmd.RouteModel)
			if e != nil {
				return seam.HeartbeatSchedule{}, false, e
			}
			current.ExpectedConfigRevision, current.RouteModel, prepared = snapshot.Revision, route, ready
		}
		if e := s.Conversations.ValidateEndpointTx(ctx, nil, endpoint); e != nil {
			return seam.HeartbeatSchedule{}, false, e
		}
		existing, e := s.Store.ReadScheduleTx(ctx, nil, endpoint.PrincipalID, cmd.ScheduleID)
		if e != nil {
			return seam.HeartbeatSchedule{}, false, e
		}
		if !pausing {
			revision, e := s.currentRevision(ctx)
			if e != nil {
				return seam.HeartbeatSchedule{}, false, e
			}
			if revision != current.ExpectedConfigRevision {
				s.Logger.Info("heartbeat.update_retry", "module", "heartbeat", "schedule_id", cmd.ScheduleID, "prepared_config_revision", current.ExpectedConfigRevision, "current_config_revision", revision, "attempt", attempt)
				continue
			}
			// Qualify before saving: a refused target must leave the schedule as it was.
			qualify := s.qualifySchedule
			if existing.StandingAgentID == current.StandingAgentID && existing.Destination.ConversationID == current.Destination.ConversationID {
				qualify = s.qualifyTarget
			}
			if e = qualify(ctx, prepared, current.StandingAgentID, current.Destination, current.ExpectedConfigRevision); e != nil {
				s.Logger.Warn("heartbeat.update_refused", "module", "heartbeat", "schedule_id", cmd.ScheduleID, "cause", e.Error())
				return seam.HeartbeatSchedule{}, false, e
			}
		}
		return s.Store.UpdateTx(ctx, nil, endpoint.PrincipalID, current)
	}
	return seam.HeartbeatSchedule{}, false, errors.New("heartbeat: configuration kept changing while saving; try again")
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
	if err := s.endpointAllowed(endpoint); err != nil {
		return seam.HeartbeatSchedulePage{}, err
	}
	return s.Store.List(ctx, endpoint.PrincipalID, cursor, limit)
}

func (s *Service) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	if err := s.endpointAllowed(endpoint); err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	return s.Store.Read(ctx, endpoint.PrincipalID, scheduleID)
}

func (s *Service) Occurrences(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID, cursor string, limit int) (seam.HeartbeatOccurrencePage, error) {
	if err := s.endpointAllowed(endpoint); err != nil {
		return seam.HeartbeatOccurrencePage{}, err
	}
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

func (s *Service) Release(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand) (seam.HeartbeatOccurrence, bool, error) {
	trace := s.releaseTrace(cmd)
	if err := s.endpointAllowed(endpoint); err != nil {
		trace.refused("endpoint_unqualified", err)
		return seam.HeartbeatOccurrence{}, false, err
	}
	if cmd.CommandID == "" || cmd.OccurrenceID == "" || cmd.ExpectedResolutionRevision < 0 {
		err := errors.New("heartbeat: release command is invalid")
		trace.refused("command_invalid", err)
		return seam.HeartbeatOccurrence{}, false, err
	}
	// Read shared inbox delivery once before opening the writer. StopWakeTx
	// rechecks and removes only this pending wake item under the same writer.
	o, err := s.Store.ReadOccurrence(ctx, endpoint.PrincipalID, cmd.OccurrenceID)
	if err != nil {
		trace.refused("occurrence_read_failed", err)
		return seam.HeartbeatOccurrence{}, false, err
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
			return o, false, err
		}
		view, readErr := s.Conversations.ReadInboxWake(ctx, producer, o.WakeOriginID)
		if readErr != nil {
			trace.refused("inbox_read_failed", readErr)
			return o, false, readErr
		}
		if validationErr := validateHeartbeatInboxItem(o, view); validationErr != nil {
			trace.refused("inbox_identity_mismatch", validationErr)
			return o, false, validationErr
		}
		actual = view.Result
		if actual != nil && actual.Outcome == seam.OutcomeUncertain {
			err = errors.New("heartbeat: uncertain invocation requires recovery")
			trace.refused("uncertain_requires_recovery", err)
			return o, false, err
		}
		if view.Accepted != nil && view.Result == nil {
			err = errors.New("heartbeat: shared inbox batch is still active")
			trace.refused("shared_batch_active", err)
			return o, false, err
		}
	}
	if err = s.Conversations.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		trace.refused("endpoint_unavailable", err)
		return o, false, err
	}
	o, err = s.Store.ReadOccurrenceTx(ctx, nil, endpoint.PrincipalID, cmd.OccurrenceID)
	if err != nil {
		trace.refused("occurrence_recheck_failed", err)
		return o, false, err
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
			return o, false, err
		}
		reason := string(actual.Outcome)
		if resolution == seam.HeartbeatResolutionOperatorReleased {
			reason = "operator_terminal_release"
		}
		resolved, replayed, resolveErr := s.Store.ResolveOccurrenceTx(ctx, nil, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: resolution, ReferenceID: actual.ReceiptID, HoldReason: reason})
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, replayed, resolveErr
		}
		trace.released("settled_shared_batch", resolution, actual.ReceiptID, reason, replayed)
		return resolved, replayed, nil
	}
	if o.WakeOriginID != "" {
		stop, stopErr := s.Conversations.StopWakeTx(ctx, nil, producer, seam.WakeStopCommand{CommandID: cmd.CommandID, WakeWorkOriginID: o.WakeOriginID, ProducerRevision: 1})
		if stopErr != nil {
			trace.refused("wake_stop_rejected", stopErr)
			return o, false, stopErr
		}
		if stop.Disposition != "stopped" || stop.Stop == nil {
			err = errors.New("heartbeat: wake was already admitted; release did not stop it")
			trace.refused("wake_already_admitted", err)
			return o, false, err
		}
		trace.withdrawn(stop)
		resolved, replayed, resolveErr := s.Store.ResolveOccurrenceTx(ctx, nil, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: stop.Stop.ReceiptID, HoldReason: "wake_stopped"})
		if resolveErr != nil {
			trace.refused("resolution_rejected", resolveErr)
			return o, replayed, resolveErr
		}
		trace.released("wake_withdrawn", seam.HeartbeatResolutionOperatorReleased, stop.Stop.ReceiptID, "wake_stopped", replayed)
		return resolved, replayed, nil
	}
	if o.State != seam.HeartbeatOccurrenceHeld {
		err = errors.New("heartbeat: unadmitted occurrence is not held")
		trace.refused("unadmitted_not_held", err)
		return o, false, err
	}
	resolved, replayed, resolveErr := s.Store.ResolveOccurrenceTx(ctx, nil, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, ExpectedResolutionRevision: cmd.ExpectedResolutionRevision, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: cmd.CommandID})
	if resolveErr != nil {
		trace.refused("resolution_rejected", resolveErr)
		return o, replayed, resolveErr
	}
	trace.released("held_occurrence", seam.HeartbeatResolutionOperatorReleased, cmd.CommandID, o.HoldReason, replayed)
	return resolved, replayed, nil
}

var _ seam.HeartbeatControl = (*Service)(nil)
