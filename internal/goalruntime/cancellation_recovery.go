package goalruntime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SettleStaleCancellations gives every stop cancellation a previous process left
// dispatch_pending or requested (by boot epoch, goals.PendingGoalCancellations)
// its result. Operations end with the process, so none of them can still be cancelled: one whose
// transcript holds a terminal outcome is already_terminal with that outcome,
// the rest are interrupted. The count is logged as one receipt line.
func (r *Runtime) SettleStaleCancellations(ctx context.Context, principal seam.OpaqueID, log *slog.Logger) error {
	if r == nil || r.store == nil {
		return nil
	}
	pending, err := r.store.PendingGoalCancellations(ctx)
	if err != nil {
		return err
	}
	var failures []error
	terminal, interrupted := 0, 0
	for _, c := range pending {
		obs := seam.GoalCancellationObservation{GoalID: c.GoalID, OperationID: c.OperationID, ObservedAt: time.Now().UTC()}
		var state seam.GoalOperationState
		if r.operationStateReader != nil {
			state, err = r.operationStateReader.ReadGoalOperationState(ctx, principal, c.OperationID)
			if err != nil {
				failures = append(failures, err)
				continue
			}
		}
		if state.Known && state.Terminal {
			obs.State, obs.Cause = "already_terminal", state.State
		} else {
			obs.State, obs.Cause = "interrupted", "Cancellation was not confirmed before the process ended."
			if c.Cause != "" {
				obs.Cause += " Last observation: " + c.Cause
			}
		}
		if err = r.store.RecordGoalCancellation(ctx, obs); err != nil {
			failures = append(failures, err)
		} else if obs.State == "already_terminal" {
			terminal++
		} else {
			interrupted++
		}
	}
	if log != nil && len(pending) > 0 {
		log.Info("goal stop cancellations settled at startup", "module", "goals", "pending", len(pending),
			"already_terminal", terminal, "interrupted", interrupted, "failed", len(failures))
	}
	return errors.Join(failures...)
}
