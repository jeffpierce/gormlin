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
		tx, err := s.Ledger.BeginWrite(ctx)
		if err != nil {
			return seam.HeartbeatSchedule{}, false, err
		}
		revision, err := s.currentRevision(ctx, tx)
		if err == nil && revision != snapshot.Revision {
			tx.Rollback()
			continue
		}
		if err != nil {
			tx.Rollback()
			return seam.HeartbeatSchedule{}, false, err
		}
		out, replayed, err := s.Store.CreateTx(ctx, tx, endpoint.PrincipalID, current)
		if err == nil && !replayed {
			err = s.qualifyScheduleTx(ctx, tx, prepared, current.StandingAgentID, current.Destination, revision)
		}
		if err == nil {
			err = tx.Commit()
		}
		tx.Rollback()
		if err != nil {
			return seam.HeartbeatSchedule{}, false, err
		}
		return out, replayed, nil
	}
	return seam.HeartbeatSchedule{}, false, errors.New("heartbeat: configuration kept changing while saving; try again")
}
