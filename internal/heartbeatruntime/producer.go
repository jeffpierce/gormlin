package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func occurrenceIdentity(o seam.HeartbeatOccurrence) seam.WorkProducerIdentity {
	return seam.WorkProducerIdentity{Kind: "heartbeat.occurrence", ResourceID: o.OccurrenceID, PrincipalID: o.PrincipalID, StandingAgentID: o.Destination.StandingAgentID, ConversationID: o.Destination.ConversationID}
}

func (s *Service) occurrenceProducer(lifetime context.Context, o seam.HeartbeatOccurrence) (*conversation.WorkProducer, error) {
	identity := occurrenceIdentity(o)
	return s.Conversations.NewWorkProducer(lifetime, identity, func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		return s.Store.ValidateOccurrenceProducerTx(ctx, nil, got, revision)
	})
}

// OpenProducer reopens an attached occurrence for the executor. A pending
// occurrence is deliberately not exposed here; the scheduler uses the
// private same-writer producer path before AttachOccurrenceTx commits.
func (s *Service) OpenProducer(ctx, lifetime context.Context, resourceID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if s == nil || s.Store == nil || s.Conversations == nil || resourceID == "" {
		return nil, seam.WorkProducerIdentity{}, errors.New("heartbeat: producer authority is unavailable")
	}
	o, err := s.Store.ReadOccurrence(ctx, s.Endpoint.PrincipalID, resourceID)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	if o.WakeOriginID == "" {
		return nil, seam.WorkProducerIdentity{}, errors.New("heartbeat: occurrence has not been enrolled")
	}
	p, err := s.occurrenceProducer(lifetime, o)
	return p, occurrenceIdentity(o), err
}

// OpenProducerIdentity is the executor-facing form when a retained producer
// identity has already been selected by the work factory.
func (s *Service) OpenProducerIdentity(ctx, lifetime context.Context, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	if identity.Kind != "heartbeat.occurrence" || identity.PrincipalID != s.Endpoint.PrincipalID {
		return nil, errors.New("heartbeat: producer identity is outside endpoint scope")
	}
	o, err := s.Store.ReadOccurrence(ctx, identity.PrincipalID, identity.ResourceID)
	if err != nil {
		return nil, err
	}
	if o.WakeOriginID == "" || occurrenceIdentity(o) != identity {
		return nil, errors.New("heartbeat: producer identity does not match occurrence")
	}
	return s.occurrenceProducer(lifetime, o)
}
