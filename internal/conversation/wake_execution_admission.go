package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWake joins immutable source provenance and common inbox admission.
// It performs no provider work.
func (s *Store) AdmitInboxWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil {
		return wake, admissionProtocol("store_unavailable", "The wake admission store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	if input.InboxOrigin == "goal" {
		return wake, admissionProtocol("goal_inbox_binding", "Goal continuation requires its goal binding.")
	}
	cmd, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	return s.admitWake(ctx, producer, cmd)
}
