package goalruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancelStoppedOperations cancels the primary operations a stopped goal was
// running and records each cancellation observation on the goal.
func (r *Runtime) cancelStoppedOperations(effectsCtx context.Context, receipt seam.GoalReceipt, principal seam.OpaqueID) (err error) {
	for _, ref := range receipt.OperationRefs {
		if ref.OperationID == "" || ref.Role == "delegated" {
			continue
		}
		observation := seam.GoalCancellationObservation{GoalID: receipt.GoalID, OperationID: ref.OperationID, ObservedAt: time.Now().UTC()}
		var state seam.GoalOperationState
		var stateErr error
		if r.operationStateReader != nil {
			state, stateErr = r.operationStateReader.ReadGoalOperationState(effectsCtx, principal, ref.OperationID)
		}
		if stateErr == nil && state.Known && state.Terminal {
			observation.State, observation.Cause = "already_terminal", state.State
			if recordErr := r.store.RecordGoalCancellation(effectsCtx, observation); recordErr != nil {
				err = errors.Join(err, recordErr)
			}
			continue
		}
		if r.cancel == nil {
			observation.State, observation.Cause = "unavailable", "message cancellation authority is not composed"
		} else {
			outcome, cancelErr := r.cancel.Cancel(effectsCtx, ref.OperationID)
			observation.State = string(outcome)
			if cancelErr != nil {
				observation.Cause = cancelErr.Error()
			}
		}
		if recordErr := r.store.RecordGoalCancellation(effectsCtx, observation); recordErr != nil {
			err = errors.Join(err, recordErr)
		}
	}
	return err
}
