package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// queueBlock is why a claimed run could not be queued yet; it is tried again.
type queueBlock struct {
	cause string
	err   error
}

// text is the saved cause: the code, then what was observed.
func (b *queueBlock) text() string {
	if b.err == nil {
		return b.cause
	}
	return boundCause(b.cause + ": " + b.err.Error())
}

// qualifyDue checks the schedule's conversation and agent for one run.
func (s *Service) qualifyDue(ctx context.Context, schedule seam.HeartbeatSchedule, prepared *config.PreparedStandingAgent, prepareErr error) (seam.ConversationCoordinate, *queueBlock) {
	destination, err := s.Conversations.ReadConversationCoordinate(ctx, schedule.Destination.ConversationID)
	if err != nil {
		return schedule.Destination, &queueBlock{cause: "destination_unavailable", err: err}
	}
	if destination.StandingAgentID != schedule.StandingAgentID {
		return schedule.Destination, &queueBlock{cause: "destination_changed"}
	}
	// Provider selection is deliberately not qualified against the schedule's
	// saved historical route. The common inbox resolves the live choice at send.
	if prepareErr != nil {
		return destination, &queueBlock{cause: "agent_unavailable", err: prepareErr}
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgent(ctx, prepared)
	if err != nil {
		return destination, &queueBlock{cause: "agent_unavailable", err: err}
	}
	if definition != nil && !definition.Enabled {
		return destination, &queueBlock{cause: "agent_disabled"}
	}
	return destination, nil
}

func asTyped(err error) (seam.TypedError, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed, true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return typed, false
}
