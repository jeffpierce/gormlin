package heartbeatruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Create(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleCreate) (seam.HeartbeatSchedule, bool, error) {
	{
		snapshot, prepared, route, err := s.scheduleChoice(ctx, cmd.StandingAgentID, cmd.RouteModel)
		if err != nil {
			return seam.HeartbeatSchedule{}, false, err
		}
		current := cmd
		current.ExpectedConfigRevision, current.RouteModel = snapshot.Revision, route
		// Qualify before saving: a refused target must leave no schedule behind.
		if err = s.qualifySchedule(ctx, prepared, current.StandingAgentID, current.Destination, snapshot.Revision); err != nil {
			s.Logger.Warn("heartbeat.create_refused", "module", "heartbeat", "agent_id", current.StandingAgentID, "cause", err.Error())
			return seam.HeartbeatSchedule{}, false, err
		}
		return s.Store.CreateTx(ctx, endpoint.PrincipalID, current)
	}
}
