package dagcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AnswerHeldOperation gives reply to a worker that is waiting on a hold, as
// the ruling that hold asked for, and reports whether a hold was answered. A
// steer addressed to a worker that is waiting for an answer is that answer:
// it reaches the worker now, through the call it is parked in, rather than
// waiting behind the hold it was sent to end.
func (s *Service) AnswerHeldOperation(ctx context.Context, operation seam.OpaqueID, reply string) (bool, error) {
	hold, found, err := s.cfg.Store.OpenHoldOfOperation(ctx, operation)
	if err != nil || !found {
		return false, err
	}
	out, err := s.RuleHold(ctx, seam.DAGHoldRulingCommand{CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		RunID: hold.RunID, TaskID: hold.TaskID, ExpectedAttemptID: hold.AttemptID, HoldID: hold.HoldID,
		ExpectedHoldGeneration: hold.Generation, Action: "reply", Reply: reply})
	if err != nil {
		return false, err
	}
	s.cfg.Logger.Info("DAG hold answered by a steer", "receipt", true, "operation_id", operation, "run_id", hold.RunID,
		"task_id", hold.TaskID, "hold_id", hold.HoldID, "hold_generation", hold.Generation, "applied", out.Applied,
		"disposition", out.Disposition)
	return out.Applied, nil
}
