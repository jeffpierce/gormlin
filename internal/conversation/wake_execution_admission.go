package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWakeTx joins immutable source provenance and common inbox admission.
// It performs no provider work.
func (s *Store) AdmitInboxWakeTx(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil {
		return wake, admissionProtocol("store_unavailable", "The wake admission store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	cmd, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	return s.admitWake(ctx, producer, cmd)
}
