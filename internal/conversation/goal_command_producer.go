package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const GoalCommandWorkProducerKind = "goal.command"

// OpenGoalCommandWorkProducer creates a capability for an already accepted
// host goal command to append through the ordinary conversation inbox. It
// admits no provider operation and is bound to the exact principal and chat.
func (s *Store) OpenGoalCommandWorkProducer(ctx, lifetime context.Context, principal seam.OpaqueID, target seam.ConversationCoordinate, commandID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, error) {
	var identity seam.WorkProducerIdentity
	if target.ConversationID == "" || target.StandingAgentID == "" || commandID == "" || !boundedIdentity(string(commandID), 512) {
		return nil, identity, producerUnavailable("goal_command_producer_identity")
	}
	current, err := readCoordinate(ctx, target.ConversationID)
	if err != nil {
		return nil, identity, err
	}
	if current.StandingAgentID != target.StandingAgentID {
		return nil, identity, producerUnavailable("goal_command_producer_scope")
	}
	identity = seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: commandID,
		PrincipalID: principal, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	validator := func(ctx context.Context, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("goal_command_producer_revision")
		}
		current, err := readCoordinate(ctx, identity.ConversationID)
		if err != nil {
			return err
		}
		if current.StandingAgentID != identity.StandingAgentID {
			return producerUnavailable("goal_command_producer_scope")
		}
		return nil
	}
	producer, err := s.NewWorkProducer(lifetime, identity, validator)
	return producer, identity, err
}
