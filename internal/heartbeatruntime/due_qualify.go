package heartbeatruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) qualifyDue(ctx context.Context, tx *ledger.WriteTx, schedule seam.HeartbeatSchedule, preparedRevision uint64, prepared *config.PreparedStandingAgent, prepareErr error) (uint64, seam.ConversationCoordinate, *seam.RouteModelCoordinate, string) {
	revision, err := s.currentRevision(ctx, tx)
	if err != nil {
		return 0, schedule.Destination, nil, "configuration_unavailable"
	}
	destination, err := s.Conversations.ReadConversationCoordinateTx(ctx, tx, schedule.Destination.ConversationID)
	if err != nil || destination.StandingAgentID != schedule.StandingAgentID {
		return revision, schedule.Destination, nil, "destination_unavailable"
	}
	// Provider selection is deliberately not qualified against the schedule's
	// saved historical route. The common inbox resolves the live choice at send.
	route := (*seam.RouteModelCoordinate)(nil)
	if prepareErr != nil || preparedRevision != revision {
		return revision, destination, route, "agent_unavailable"
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, tx, prepared)
	if err != nil || (definition != nil && !definition.Enabled) {
		return revision, destination, route, "agent_unavailable"
	}
	return revision, destination, route, ""
}
