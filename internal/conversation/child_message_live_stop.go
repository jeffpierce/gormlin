package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func childMessageCallerMatches(caller seam.WorkProducerIdentity, admission seam.ChildAdmission) bool {
	wanted := admission.Producer
	return wanted.Kind == MessageWorkProducerKind && wanted.ConversationID == caller.ConversationID &&
		wanted.StandingAgentID == caller.StandingAgentID && wanted.PrincipalID == caller.PrincipalID &&
		admission.Source.ConversationID == caller.ConversationID && admission.Source.StandingAgentID == caller.StandingAgentID
}

// The accepted parent turn already binds the principal, conversation and
// standing agent. Live child control uses those facts before transcript reads.
func liveChildMessageCaller(ctx context.Context, operation seam.OpaqueID) (seam.WorkProducerIdentity, error) {
	var identity seam.WorkProducerIdentity
	in, ok := dispatchIntentFor(string(operation))
	if !ok {
		return identity, producerUnavailable("message_operation_not_in_process")
	}
	actual, origin, err := readAcceptedDispatch(ctx, operation)
	if err != nil {
		return identity, err
	}
	var accepted seam.Accepted
	if len(in.AcceptedJSON) > maxJournalPayload || json.Unmarshal([]byte(in.AcceptedJSON), &accepted) != nil {
		return identity, producerUnavailable("child_caller_acceptance_changed")
	}
	principal, err := conversationPrincipalID(ctx)
	if err != nil {
		return identity, err
	}
	identity = seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: operation,
		PrincipalID: principal, ConversationID: actual.ConversationID, StandingAgentID: actual.StandingAgentID}
	return identity, qualifyChildMessageAcceptance(accepted, actual, origin, identity)
}

func (s *Store) openLiveChildMessageProducer(ctx, lifetime context.Context, callerOperation seam.OpaqueID, admission seam.ChildAdmission) (*WorkProducer, seam.WorkProducerIdentity, error) {
	wanted := admission.Producer
	caller, err := liveChildMessageCaller(ctx, callerOperation)
	if err != nil {
		return nil, wanted, err
	}
	if !childMessageCallerMatches(caller, admission) {
		return nil, wanted, producerUnavailable("child_parent_scope")
	}
	if callerOperation != wanted.ResourceID {
		original, err := liveChildMessageCaller(ctx, wanted.ResourceID)
		if err != nil {
			return nil, wanted, err
		}
		if original != wanted {
			return nil, wanted, producerUnavailable("child_original_producer_changed")
		}
	}
	producer, err := s.NewWorkProducer(lifetime, wanted, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	return producer, wanted, err
}
