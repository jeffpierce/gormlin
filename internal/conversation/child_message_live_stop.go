package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// liveMessageCaller reads the accepted operation this process holds for the
// caller and names its exact principal, standing agent and conversation. The
// principal is the operation's accepted actor, checked against this process;
// nothing re-reads or re-compares the producer resource.
func liveMessageCaller(ctx context.Context, operation seam.OpaqueID) (seam.WorkProducerIdentity, seam.Accepted, error) {
	accepted, origin, err := readAcceptedDispatch(ctx, operation)
	if err != nil {
		return seam.WorkProducerIdentity{}, accepted, err
	}
	principal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
		if origin.Endpoint.PrincipalID != "" && origin.Endpoint.PrincipalID != principal {
			return seam.WorkProducerIdentity{}, accepted, producerUnavailable("child_caller_principal")
		}
	}
	process, err := conversationPrincipalID(ctx)
	if err != nil {
		return seam.WorkProducerIdentity{}, accepted, err
	}
	if principal == "" || principal != process {
		return seam.WorkProducerIdentity{}, accepted, producerUnavailable("child_caller_principal")
	}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: operation,
		PrincipalID: principal, ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID}
	return identity, accepted, nil
}

// childOwnerCallerMatches reports whether the live caller is the child's saved
// owner conversation acting as the same principal and standing agent. A chat
// of the same agent is not this child's owner.
func childOwnerCallerMatches(caller, owner seam.WorkProducerIdentity) bool {
	return caller.ConversationID == owner.ConversationID && childMessageOwnerMatches(caller, owner)
}

func childMessageOwnerMatches(caller, owner seam.WorkProducerIdentity) bool {
	return owner.Kind == MessageWorkProducerKind && caller.Kind == MessageWorkProducerKind &&
		caller.PrincipalID != "" && caller.PrincipalID == owner.PrincipalID &&
		caller.StandingAgentID != "" && caller.StandingAgentID == owner.StandingAgentID
}

func (s *Store) openLiveChildMessageProducer(ctx, lifetime context.Context, callerOperation seam.OpaqueID, admission seam.ChildAdmission) (*WorkProducer, seam.WorkProducerIdentity, error) {
	owner := admission.Producer
	caller, _, err := liveMessageCaller(ctx, callerOperation)
	if err != nil {
		return nil, owner, err
	}
	if !childOwnerCallerMatches(caller, owner) {
		return nil, owner, producerUnavailable("child_parent_scope")
	}
	producer, err := s.openProducerForIdentity(lifetime, owner)
	return producer, owner, err
}
