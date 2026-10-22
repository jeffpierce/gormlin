package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MarkDispatched records the exact provider boundary after possible-effect
// reservation and before the adapter issues HTTP Do or native turn/start.
// A missing marker keeps Calls unknown; it is never inferred from attempts.
func (s *Store) MarkDispatched(ctx context.Context, id seam.OpaqueID, at time.Time) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := loadView(ctx, tx, id)
	if err != nil {
		return err
	}
	if v.EffectAt == nil {
		return errors.New("usage dispatch marker requires effect reservation")
	}
	if v.DispatchedAt != nil {
		return nil
	}
	if v.FinishedAt != nil {
		return errors.New("usage dispatch marker after terminal attempt")
	}
	if s.dispatchGuard != nil {
		if err := s.dispatchGuard(ctx, tx, v.Attribution.OperationID); err != nil {
			return err
		}
	}
	if err := s.guardPolicyEffect(ctx, tx, v); err != nil {
		return err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	v.DispatchedAt = &at
	if err := saveView(ctx, tx, v); err != nil {
		return err
	}
	if s.policyAdmission != nil {
		if err := s.policyAdmission.ObserveDispatch(ctx, tx, v); err != nil {
			return err
		}
	}
	if err := bump(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: provider dispatch marked", "module", "usage", "receipt", true, "operation_id", v.Attribution.OperationID, "attempt_id", id, "dispatched_at", at)
	return nil
}
