package heartbeatruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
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
		return s.returned(s.Store.Update(ctx, endpoint.PrincipalID, current))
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
	page, err := s.Store.List(ctx, endpoint.PrincipalID, cursor, limit)
	if err != nil {
		return page, err
	}
	for i := range page.Schedules {
		page.Schedules[i] = s.withListening(page.Schedules[i])
	}
	return page, nil
}

func (s *Service) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	return s.returned(s.Store.Read(ctx, endpoint.PrincipalID, scheduleID))
}

func (s *Service) Occurrences(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID, cursor string, limit int) (seam.HeartbeatOccurrencePage, error) {
	page, err := s.Store.ListOccurrences(ctx, endpoint.PrincipalID, scheduleID, cursor, limit)
	if err != nil {
		return seam.HeartbeatOccurrencePage{}, err
	}
	for i := range page.Occurrences {
		occurrence := page.Occurrences[i]
		if occurrence.Resolution == "" || occurrence.Resolution == seam.HeartbeatResolutionInterrupted || occurrence.State == seam.HeartbeatOccurrenceHeld {
			occurrence.Execution = s.observeOccurrenceExecution(ctx, occurrence)
		}
		page.Occurrences[i] = occurrence
	}
	return page, nil
}

var _ seam.HeartbeatControl = (*Service)(nil)
