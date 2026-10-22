package usage

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetPolicyParkWriter is installed once, before the store is published. The
// conversation owner writes inside the existing usage admission transaction.
func (s *Store) SetPolicyParkWriter(writer func(context.Context, *ledger.WriteTx, seam.UsageAttemptView, seam.PolicyParkPreparation) error) {
	s.policyParkWriter = writer
}

func (s *Store) BeginPreparedAttempt(ctx context.Context, attribution seam.UsageAttribution, preparation seam.PolicyParkPreparation) error {
	checkpoint := preparation.Checkpoint
	if checkpoint.SchemaVersion != seam.PolicyParkCheckpointSchema || checkpoint.OperationID != attribution.OperationID ||
		checkpoint.PendingAttemptID != attribution.AttemptID {
		return errors.New("usage: pending policy checkpoint does not match the exact attempt")
	}
	return s.beginAttempt(ctx, attribution, &preparation)
}

func (s *Store) retainPolicyPark(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	if s.policyParkWriter == nil {
		return errors.New("usage: exact pending-work policy park writer is unavailable")
	}
	if err := s.policyParkWriter(ctx, tx, view, preparation); err != nil {
		return err
	}
	return nil
}

func (s *Store) verifyPolicyParkReplay(ctx context.Context, tx *ledger.WriteTx, attribution seam.UsageAttribution, preparation seam.PolicyParkPreparation) error {
	view, err := loadView(ctx, tx, attribution.AttemptID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(view.Attribution, attribution) {
		return newAdmissionError(errors.New("usage attempt identity conflicts with retained attribution"), &view, true)
	}
	if view.Outcome != "held" {
		return nil // The ordinary existing-attempt fence still refuses dispatch.
	}
	preparation.ExistingOnly = true
	return s.retainPolicyPark(ctx, tx, view, preparation)
}

func (s *Store) logPolicyPark(view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) {
	s.log.Info("usage: pending ceiling boundary parked", "module", "usage", "operation_id", view.Attribution.OperationID,
		"attempt_id", view.Attribution.AttemptID, "park_id", view.Attribution.AttemptID,
		"checkpoint_phase", preparation.Checkpoint.Phase, "config_revision", view.Attribution.ConfigRevision,
		"reason", view.Reason, "provider_dispatch_attempted", false)
}

var _ seam.PolicyParkAdmissionWriter = (*Store)(nil)
