package heartbeatruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Create(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleCreate) (seam.HeartbeatSchedule, error) {
	{
		snapshot, prepared, route, err := s.scheduleChoice(ctx, cmd.StandingAgentID, cmd.RouteModel)
		if err != nil {
			return seam.HeartbeatSchedule{}, err
		}
		current := cmd
		current.ExpectedConfigRevision, current.RouteModel = snapshot.Revision, route
		// Qualify before saving: a refused target must leave no schedule behind.
		if err = s.qualifySchedule(ctx, prepared, current.StandingAgentID, current.Destination, snapshot.Revision); err != nil {
			s.Logger.Info("heartbeat.create_refused", "module", "heartbeat", "receipt", true, "agent_id", current.StandingAgentID, "cause", err.Error())
			return seam.HeartbeatSchedule{}, err
		}
		saved, err := s.Store.Create(ctx, endpoint.PrincipalID, current)
		s.logScheduleItem(seam.ConfigItemAdd, cmd.CommandID, saved.ScheduleID, 0, saved.Revision, itemOutcome(err), err)
		return s.returned(saved, err)
	}
}
