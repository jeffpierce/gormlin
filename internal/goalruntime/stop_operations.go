package goalruntime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancelOperation cancels one primary operation of a stopped goal and returns what was observed. It
// records nothing: a Stop cancels first and writes the observations after (recordCancellations).
func (r *Runtime) cancelOperation(effectsCtx context.Context, goalID seam.OpaqueID, op seam.OpaqueID, principal seam.OpaqueID) seam.GoalCancellationObservation {
	started := time.Now()
	observation := seam.GoalCancellationObservation{GoalID: goalID, OperationID: op, ObservedAt: started.UTC()}
	var state seam.GoalOperationState
	var stateErr error
	if r.operationStateReader != nil {
		state, stateErr = r.operationStateReader.ReadGoalOperationState(effectsCtx, principal, op)
	}
	switch {
	case stateErr == nil && state.Known && state.Terminal:
		observation.State, observation.Cause = "already_terminal", state.State
	case r.cancel == nil:
		observation.State, observation.Cause = "unavailable", "message cancellation authority is not composed"
	default:
		outcome, cancelErr := r.cancel.Cancel(effectsCtx, op)
		observation.State = string(outcome)
		if cancelErr != nil {
			observation.Cause = cancelErr.Error()
		}
	}
	level := slog.LevelInfo
	if observation.State == "unavailable" || observation.Cause != "" && observation.State != "already_terminal" {
		level = slog.LevelWarn
	}
	slog.Default().Log(effectsCtx, level, "goal stop operation cancel", "module", "goals", "receipt", true, "goal_id", goalID, "operation_id", op,
		"outcome", observation.State, "cause", observation.Cause, "elapsed_ms", time.Since(started).Milliseconds())
	return observation
}

// recordCancellations writes the observations a Stop made onto the goal, after the cancels took effect.
func (r *Runtime) recordCancellations(effectsCtx context.Context, observations []seam.GoalCancellationObservation) (err error) {
	for _, observation := range observations {
		if recordErr := r.store.RecordGoalCancellation(effectsCtx, observation); recordErr != nil {
			slog.Default().Warn("goal stop could not record a cancellation", "module", "goals", "goal_id", observation.GoalID,
				"operation_id", observation.OperationID, "cause", recordErr.Error(), "effect", "the operation was cancelled; its observation is missing from the goal")
			err = errors.Join(err, recordErr)
		}
	}
	return err
}
