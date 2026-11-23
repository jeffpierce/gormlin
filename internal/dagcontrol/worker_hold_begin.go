package dagcontrol

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A storage failure at the commit boundary may leave a durable hold. Keep its
// owner parked and replay the same operation/call instead of returning an error
// that the provider could interpret as permission to continue. The retries back
// off from 1 s to 30 s; the first failure (and a change of cause) is one WARN,
// and the success after failures is one INFO, so a long outage is not a line
// every second.
func (s *Service) beginWorkerHold(ctx context.Context, actor seam.DAGWorkerIdentity, request seam.DAGHoldRequest) (seam.DAGHoldSnapshot, error) {
	var lastCause string
	delay, failures, started := time.Second, 0, time.Now()
	for {
		hold, err := s.cfg.Store.BeginHold(ctx, actor, request)
		if err == nil {
			if failures > 0 {
				s.cfg.Logger.Info("DAG hold recorded after retries", "operation_id", actor.OperationID, "tool_call_id", actor.ToolCallID,
					"hold_id", hold.HoldID, "failures", failures, "waited_ms", time.Since(started).Milliseconds())
			}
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
		failures++
		if currentCause := cause(err); currentCause != lastCause {
			s.cfg.Logger.Warn("DAG hold could not be recorded; worker stays parked", "operation_id", actor.OperationID,
				"tool_call_id", actor.ToolCallID, "cause", currentCause, "detail", causeDetail(err), "effect", "the worker waits and the record is retried with backoff up to 30 s")
			lastCause = currentCause
		}
		timer := time.NewTimer(delay)
		if delay *= 2; delay > 30*time.Second {
			delay = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			timer.Stop()
			return seam.DAGHoldSnapshot{}, ctx.Err()
		case <-timer.C:
		}
	}
}
