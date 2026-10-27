package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const GoalCommandWorkProducerKind = "goal.command"

// OpenGoalCommandWorkProducer creates a capability for an already accepted
// host goal command to append through the ordinary conversation inbox. It
// admits no provider operation and is bound to the exact principal and chat.
func (s *Store) OpenGoalCommandWorkProducer(ctx, lifetime context.Context, principal seam.OpaqueID, target seam.ConversationCoordinate, commandID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, error) {
	var identity seam.WorkProducerIdentity
	if principal == "" || target.ConversationID == "" || target.StandingAgentID == "" || commandID == "" || !boundedIdentity(string(commandID), 512) {
		return nil, identity, producerUnavailable("goal_command_producer_identity")
	}
	currentPrincipal, err := joinPrincipalID(ctx)
	if err != nil {
		return nil, identity, err
	}
	current, err := coordinateTx(ctx, nil, target.ConversationID)
	if err != nil {
		return nil, identity, err
	}
	if currentPrincipal != principal || current.StandingAgentID != target.StandingAgentID {
		return nil, identity, producerUnavailable("goal_command_producer_scope")
	}
	identity = seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: commandID,
		PrincipalID: principal, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	validator := func(ctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("goal_command_producer_revision")
		}
		principalID, err := joinPrincipalID(ctx)
		if err != nil {
			return err
		}
		current, err := coordinateTx(ctx, nil, identity.ConversationID)
		if err != nil {
			return err
		}
		if principalID != identity.PrincipalID || current.StandingAgentID != identity.StandingAgentID {
			return producerUnavailable("goal_command_producer_scope")
		}
		return nil
	}
	producer, err := s.NewWorkProducer(lifetime, identity, validator)
	return producer, identity, err
}
