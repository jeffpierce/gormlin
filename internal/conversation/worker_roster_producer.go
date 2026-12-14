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
	if err = producer.validFor(s); err != nil {
		return nil, err
	}
	// The host chooses the live operation to cancel. A callback that opened
	// another parent would stop the wrong worker even for the same operator.
	if producer.identity != wanted {
		return nil, admissionProtocol("worker_roster_stop_target", "The live worker belongs to a different assignment. Refresh the roster before stopping it.")
	}
	return producer, nil
}
