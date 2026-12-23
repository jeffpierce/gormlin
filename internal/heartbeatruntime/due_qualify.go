package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// queueBlock is why a claimed run could not be queued. A final cause cannot
// clear by itself, so the run ends at once; any other is tried again.
type queueBlock struct {
	cause string
	err   error
	final bool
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
		return schedule.Destination, &queueBlock{cause: "destination_unavailable", err: err, final: typedCode(err) == seam.CodeConversationMissing}
	}
	if destination.StandingAgentID != schedule.StandingAgentID {
		return schedule.Destination, &queueBlock{cause: "destination_changed", final: true}
	}
	// Provider selection is deliberately not qualified against the schedule's
	// saved historical route. The common inbox resolves the live choice at send.
	if prepareErr != nil {
		return destination, &queueBlock{cause: "agent_unavailable", err: prepareErr, final: agentGone(prepareErr)}
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgent(ctx, prepared)
	if err != nil {
		return destination, &queueBlock{cause: "agent_unavailable", err: err}
	}
	if definition != nil && !definition.Enabled {
		return destination, &queueBlock{cause: "agent_disabled", final: true}
	}
	return destination, nil
}

// agentGone: the Palace answered and has no such agent. The same code also
// covers a Palace that is not ready yet, which clears by itself.
func agentGone(err error) bool {
	typed, ok := asTyped(err)
	return ok && typed.Code == seam.CodeAgentUnavailable && typed.UnderlyingCause.Type == "identity_unavailable"
}

// admissionFinal: the inbox refused this run itself (its conversation is gone
// or belongs to another agent, or the command is invalid), rather than failing
// to take it now.
func admissionFinal(err error) bool {
	typed, ok := asTyped(err)
	return ok && (typed.Retryability == seam.RetryNever || typed.Retryability == seam.RetryAfterUserAction)
}

func typedCode(err error) seam.Code {
	typed, _ := asTyped(err)
	return typed.Code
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
