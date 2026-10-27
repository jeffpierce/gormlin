package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Create(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleCreate) (seam.HeartbeatSchedule, bool, error) {
	if err := s.endpointAllowed(endpoint); err != nil {
		return seam.HeartbeatSchedule{}, false, err
	}
	for attempt := 0; attempt < 3; attempt++ {
		snapshot, prepared, route, err := s.scheduleChoice(ctx, cmd.StandingAgentID, cmd.RouteModel)
		if err != nil {
			return seam.HeartbeatSchedule{}, false, err
		}
		current := cmd
		current.ExpectedConfigRevision, current.RouteModel = snapshot.Revision, route
		revision, err := s.currentRevision(ctx)
		if err != nil {
			return seam.HeartbeatSchedule{}, false, err
		}
		if revision != snapshot.Revision {
			s.Logger.Info("heartbeat.create_retry", "module", "heartbeat", "prepared_config_revision", snapshot.Revision, "current_config_revision", revision, "attempt", attempt)
			continue
		}
		// Qualify before saving: a refused target must leave no schedule behind.
		if err = s.qualifySchedule(ctx, prepared, current.StandingAgentID, current.Destination, revision); err != nil {
			s.Logger.Warn("heartbeat.create_refused", "module", "heartbeat", "agent_id", current.StandingAgentID, "cause", err.Error())
			return seam.HeartbeatSchedule{}, false, err
		}
		return s.Store.CreateTx(ctx, nil, endpoint.PrincipalID, current)
	}
	return seam.HeartbeatSchedule{}, false, errors.New("heartbeat: configuration kept changing while saving; try again")
}
