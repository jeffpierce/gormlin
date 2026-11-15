package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetWorkerRosterProducerOpener joins the host's exact producer owners before
// the roster is published. Operator access is principal-wide, not scoped to
// a newly accepted parent tool operation.
func (s *Store) SetWorkerRosterProducerOpener(open func(context.Context, context.Context, seam.WorkProducerIdentity) (*WorkProducer, error)) {
	s.workerRosterProducer = open
}

func validWorkerRosterAdmission(admission seam.ChildAdmission) bool {
	identity := admission.Producer
	return validProducerIdentity(identity) && boundedIdentity(string(identity.PrincipalID), 512) && admission.ProducerRevision > 0 &&
		boundedIdentity(string(admission.WorkOriginID), 512) && boundedIdentity(string(admission.Child.ConversationID), 512) && boundedIdentity(string(admission.Child.StandingAgentID), 512) && !admission.CreatedAt.IsZero() &&
		admission.Source.ConversationID == identity.ConversationID && admission.Source.StandingAgentID == identity.StandingAgentID
}

func (s *Store) openWorkerRosterProducer(ctx context.Context, wanted seam.WorkProducerIdentity) (*WorkProducer, error) {
	var producer *WorkProducer
	var err error
	if s.workerRosterProducer != nil {
		producer, err = s.workerRosterProducer(ctx, ctx, wanted)
	} else if wanted.Kind == MessageWorkProducerKind {
		producer, _, _, err = s.OpenMessageWorkProducer(ctx, ctx, wanted.ResourceID)
	} else {
		return nil, admissionProtocol("worker_roster_producer_kind_unavailable", "This worker's saved producer kind is unavailable. Its retained assignment remains available for inspection.")
	}
	if err != nil {
		return nil, err
	}
	if producer == nil || producer.identity != wanted {
		return nil, admissionProtocol("worker_roster_producer_identity", "This worker's saved producer does not match its current owner. Refresh and inspect the assignment.")
	}
	if err = producer.validFor(s); err != nil {
		return nil, err
	}
	return producer, nil
}
