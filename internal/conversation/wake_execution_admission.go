package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWakeTx joins immutable source provenance and common inbox admission.
// It performs no provider work. The tx parameter is unused (wave C removes it).
func (s *Store) AdmitInboxWakeTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil {
		return wake, admissionProtocol("transaction_owner", "The wake admission store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	cmd, acceptedJSON, digest, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return wake, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	return s.admitWakeTx(ctx, nil, producer, cmd, acceptedJSON, digest, key)
}
