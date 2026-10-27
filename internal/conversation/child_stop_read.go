package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readChildStopTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID) (*seam.ChildStopReceipt, error) {
	if producer == nil || producer.store == nil {
		return nil, producerUnavailable("producer_capability_invalid")
	}
	if !boundedIdentity(string(origin), 512) {
		return nil, admissionProtocol("child_stop_origin", "The child stop origin identity is invalid.")
	}
	if err := producer.validFor(producer.store); err != nil {
		return nil, err
	}
	return readChildStopForIdentityTx(ctx, q, producer.identity, origin)
}

// childStop returns the pre-admission stop this process recorded for a child.
func (s *Store) childStop(origin seam.OpaqueID) (*seam.ChildStopReceipt, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if stop, ok := st.stops[origin]; ok {
		return &stop, nil
	}
	return nil, nil
}

func readChildStopForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, origin seam.OpaqueID) (*seam.ChildStopReceipt, error) {
	if !validProducerIdentity(identity) || !boundedIdentity(string(origin), 512) {
		return nil, admissionProtocol("child_stop_origin", "The child stop origin identity is invalid.")
	}
	evidence, err := childOriginEvidenceForIdentityTx(ctx, q, identity, origin)
	if err != nil {
		return nil, err
	}
	var receipt *seam.ChildStopReceipt
	childStates.mu.Lock()
	for _, st := range childStates.byStore {
		st.mu.Lock()
		if stop, ok := st.stops[origin]; ok {
			receipt = &stop
		}
		st.mu.Unlock()
	}
	childStates.mu.Unlock()
	if receipt == nil {
		return nil, nil
	}
	if receipt.SchemaVersion != seam.ChildStopSchema || receipt.Producer != identity || receipt.Command.ChildWorkOriginID != origin ||
		receipt.Child != evidence.Receipt.Child || receipt.Parent != evidence.Receipt.Destination || receipt.Outcome != seam.OutcomeCancelled {
		return nil, admissionProtocol("child_stop_association", "The recorded child stop is outside its child scope.")
	}
	key, err := producerKey(identity)
	if err != nil {
		return nil, err
	}
	_, invocationErr := readWorkInvocationTx(ctx, q, key, origin)
	if invocationErr == nil {
		return nil, admissionProtocol("child_stop_invocation_present", "A stopped child already has an accepted invocation.")
	}
	if !isWorkInvocationMissing(invocationErr) {
		return nil, invocationErr
	}
	return receipt, nil
}
