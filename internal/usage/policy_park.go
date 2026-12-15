package usage

import (
	"bytes"
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetPolicyParkWriter is installed once, before the store is published. The
// conversation owner writes inside the existing admission.
func (s *Store) SetPolicyParkWriter(writer func(context.Context, seam.UsageAttemptView, seam.PolicyParkPreparation) error) {
	s.policyParkWriter = writer
}

func (s *Store) BeginPreparedAttempt(ctx context.Context, attribution seam.UsageAttribution, preparation seam.PolicyParkPreparation) error {
	checkpoint := preparation.Checkpoint
	if checkpoint.SchemaVersion != seam.PolicyParkCheckpointSchema || checkpoint.OperationID != attribution.OperationID ||
		checkpoint.PendingAttemptID != attribution.AttemptID {
		return errors.New("usage: pending policy checkpoint does not match the exact attempt")
	}
	// Detach the policy data, keeping the original command and acceptance
	// borrowed until the conversation store actually opens a hold.
	preparation.Checkpoint.State = bytes.Clone(checkpoint.State)
	preparation.Resume = cloneUsageData(preparation.Resume)
	preparation.Provider = cloneUsageData(preparation.Provider)
	return s.beginAttempt(ctx, attribution, &preparation)
}

func (s *Store) retainPolicyPark(ctx context.Context, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	if s.policyParkWriter == nil {
		return errors.New("usage: exact pending-work policy park writer is unavailable")
	}
	return s.policyParkWriter(ctx, view, preparation)
}

var _ seam.PolicyParkAdmissionWriter = (*Store)(nil)
