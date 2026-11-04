package dagcontrol

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A storage failure at the commit boundary may leave a durable hold. Keep its
// owner parked and replay the same operation/call instead of returning an error
// that the provider could interpret as permission to continue.
func (s *Service) beginWorkerHold(ctx context.Context, actor seam.DAGWorkerIdentity, request seam.DAGHoldRequest) (seam.DAGHoldSnapshot, error) {
	var lastWarning time.Time
	var lastCause string
	for {
		hold, err := s.cfg.Store.BeginHold(ctx, actor, request)
		if err == nil {
			return hold, nil
		}
		if ctx.Err() != nil {
			return seam.DAGHoldSnapshot{}, ctx.Err()
		}
		var typed seam.TypedError
		if errors.As(err, &typed) {
			switch typed.Code {
			case seam.CodeDAGInvalid, seam.CodeDAGConflict, seam.CodeDAGHeld, seam.CodeGenerationStale, seam.CodeConfigStale:
				return seam.DAGHoldSnapshot{}, err
			}
		}
		currentCause := cause(err)
		if currentCause != lastCause || time.Since(lastWarning) >= time.Minute {
			s.cfg.Logger.Warn("DAG hold admission uncertain; worker remains parked", "operation_id", actor.OperationID,
				"tool_call_id", actor.ToolCallID, "cause", currentCause, "effect", "worker waits; admission retried")
			lastCause, lastWarning = currentCause, time.Now()
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return seam.DAGHoldSnapshot{}, ctx.Err()
		case <-timer.C:
		}
	}
}
