package heartbeatruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// scheduleChoice retains any route already stored on an older schedule as
// history. New schedules may omit it; neither value selects a provider turn.
func (s *Service) scheduleChoice(ctx context.Context, agent seam.OpaqueID, choice *seam.RouteModelCoordinate) (config.Snapshot, *config.PreparedStandingAgent, *seam.RouteModelCoordinate, error) {
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return snapshot, nil, nil, err
	}
	prepared, err := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, agent)
	if err != nil {
		return snapshot, nil, nil, err
	}
	return snapshot, prepared, seam.CloneRouteModelCoordinate(choice), nil
}
