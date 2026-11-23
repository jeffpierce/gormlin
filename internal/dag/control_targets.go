package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopTargets qualifies a stop_run or cancel command exactly as ControlDAG
// would (the caller, the run, the task) and returns the attempts whose child
// should be asked to stop now. dagcontrol asks them BEFORE the fence is saved:
// a Stop acts first and records after. Nothing is written here and nothing is
// refused beyond what ControlDAG itself would refuse. A repeat returns the same
// targets: asking a stopped child to stop again is harmless.
func (s *Store) StopTargets(ctx context.Context, cmd seam.DAGTaskCommand) ([]CancelWork, error) {
	if cmd.Action != seam.DAGActionStopRun && cmd.Action != seam.DAGActionCancel {
		return nil, nil
	}
	if err := s.validateControlCaller(ctx, cmd); err != nil {
		return nil, err
	}
	if err := validateControlStatic(cmd); err != nil {
		return nil, err
	}
	if err := s.qualifyControlTarget(cmd); err != nil {
		return nil, err
	}
	var out []CancelWork
	err := s.read(cmd.RunID, func(r *runDoc) error {
		if cmd.Action == seam.DAGActionCancel {
			t, a, err := s.controlTarget(r, cmd)
			if err != nil {
				return err
			}
			if w, ok := liveStopTarget(r, t, a, cmd.CommandID); ok {
				out = append(out, w)
			}
			return nil
		}
		for _, t := range r.Tasks {
			if w, ok := liveStopTarget(r, t, r.currentAttempt(t), cmd.CommandID); ok {
				out = append(out, w)
			}
		}
		return nil
	})
	return out, err
}

// liveStopTarget is the stop of one attempt whose child may still be running: it has a
// work origin, is not over, and is not held with nothing running.
func liveStopTarget(r *runDoc, t *taskDoc, a *attemptDoc, command seam.OpaqueID) (CancelWork, bool) {
	if a == nil || a.WorkOriginID == "" || a.State == "completed" || a.State == "failed" || a.State == "cancelled" || a.State == string(seam.OutcomeInterrupted) || heldWithoutWork(r, a) {
		return CancelWork{}, false
	}
	return CancelWork{CommandID: command, RunID: r.RunID, TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID}, true
}
