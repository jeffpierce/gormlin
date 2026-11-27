package dagcontrol

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Unit kinds this package ends. Each writes one canonical unit event
// (diag.StartUnit, End deferred in the same function) after its effect.
const (
	unitDAGCreate  = "dag.create"
	unitDAGControl = "dag.control"
	unitDAGPass    = "dag.pass"
)

func (s *Service) CreateDAG(ctx context.Context, c seam.DAGCreateCommand) (out seam.DAGMutation, err error) {
	spec := diag.UnitSpec{Kind: unitDAGCreate, Module: seam.ModuleDAG}
	if c.Agent != nil {
		spec.OperationID = c.Agent.Actor.OperationID
	}
	ctx, unit := diag.StartUnit(ctx, s.cfg.Logger, spec)
	defer unit.End(&err)
	unit.Set("command_id", c.CommandID)
	unit.Set("from_agent", c.Agent != nil)
	if err = s.ctx.Err(); err != nil {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.Set("refused_by", "service_closed")
		return seam.DAGMutation{}, err
	}
	stop := unit.Stage("store_create")
	out, err = s.cfg.Store.CreateDAG(ctx, c)
	stop()
	if err != nil {
		settleFailed(unit, err, seam.EffectUnknown)
		return out, err
	}
	unit.Set("run_id", out.RunID)
	unit.Set("receipt_id", out.ReceiptID)
	unit.Set("disposition", out.Disposition)
	unit.SetEffect(seam.EffectCommitted) // the store returned the saved run
	s.notify()
	return out, nil
}

// ControlDAG applies one task or run control. Its one unit event replaces the
// arrived / refused before acting / recorded / not recorded / fence not saved
// lines; actFirst adds its stop path and child counts to the same event
// through ctx (cancel_deliver.go).
func (s *Service) ControlDAG(ctx context.Context, c seam.DAGTaskCommand) (out seam.DAGMutation, err error) {
	spec := diag.UnitSpec{Kind: unitDAGControl, Module: seam.ModuleDAG}
	if c.Actor != nil {
		spec.OperationID = c.Actor.OperationID
	}
	ctx, unit := diag.StartUnit(ctx, s.cfg.Logger, spec)
	defer unit.End(&err)
	unit.Set("run_id", c.RunID)
	unit.Set("task_id", c.TaskID)
	unit.Set("action", c.Action)
	unit.Set("command_id", c.CommandID)
	unit.Set("from_agent", c.FromAgent)
	unit.Set("expected_attempt_id", c.ExpectedAttemptID)
	if err = s.ctx.Err(); err != nil {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.Set("refused_by", "service_closed")
		return seam.DAGMutation{}, err
	}
	arrived := time.Now()
	stopping := c.Action == seam.DAGActionStopRun || c.Action == seam.DAGActionCancel
	var decision dag.StopDecision
	if stopping {
		// Act first: ask the live children to stop, then save the fence (cancel_deliver.go).
		onQualified := func() {}
		if c.Action == seam.DAGActionStopRun && s.cfg.MergeConflictWake != nil {
			onQualified = func() { s.mergeWakeStops.mark(c.RunID, 1) }
		}
		stop := unit.Stage("act_first")
		decision, err = s.actFirst(ctx, c, arrived, onQualified)
		stop()
		if err != nil {
			settleFailed(unit, err, seam.EffectNone) // a refusal here stopped nothing
			return seam.DAGMutation{}, err
		}
	}
	if c.Action == seam.DAGActionStopRun && s.cfg.MergeConflictWake != nil {
		defer func() {
			s.mergeWakeStops.mark(c.RunID, -1)
			if s.mergeWakeOwed.Load() {
				s.signal("merge_wake_run_stop_settled", true)
			}
		}()
	}
	stop := unit.Stage("store_record")
	switch {
	case stopping:
		out, err = s.cfg.Store.RecordStop(ctx, decision)
	case dag.PlainRetry(c):
		out, err = s.cfg.Store.QueuePlainRetry(ctx, c)
	default:
		out, err = s.cfg.Store.ControlDAG(ctx, c)
	}
	stop()
	switch {
	case err == nil:
		unit.Set("attempt_id", out.AttemptID)
		unit.Set("receipt_id", out.ReceiptID)
		unit.Set("disposition", out.Disposition)
		unit.SetEffect(seam.EffectCommitted) // the store returned the saved control
		if out.Disposition == "retry_queued" {
			s.startQueuedRetry(dag.QueuedRetryKey{RunID: out.RunID, TaskID: out.TaskID, CommandID: out.CommandID})
		}
		s.notify()
	case stopping:
		// The children were asked to stop, but the fence that records it was not saved.
		unit.SetOutcome(seam.UnitOutcomePartial)
		unit.SetEffect(seam.EffectUnknown)
		unit.SetCause(causeOf(err))
		unit.Set("remedy", "repeat the control to retry saving the fence")
		s.notify()
	default:
		settleFailed(unit, err, seam.EffectUnknown)
	}
	return out, err
}

// settleFailed names a failed control's outcome: refused, with no effect,
// when the authority declined it as asked; otherwise the outcome is derived
// from the error (failed, timeout, cancelled) and effect is what the caller
// can vouch for. The cause is the typed cause of err.
func settleFailed(unit *diag.Unit, err error, effect seam.EffectState) {
	if refusal(err) {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		effect = seam.EffectNone
	}
	unit.SetEffect(effect)
	unit.SetCause(causeOf(err))
}

// A later leaf that owns a unit of work follows the same shape:
//
//	func (s *Service) Something(ctx context.Context, c Command) (err error) {
//		ctx, unit := diag.StartUnit(ctx, s.cfg.Logger, diag.UnitSpec{Kind: "dag.something", Module: seam.ModuleDAG})
//		defer unit.End(&err)
//		err = s.cfg.Store.Do(ctx, c)
//		if err != nil {
//			settleFailed(unit, err, seam.EffectUnknown)
//			return err
//		}
//		unit.SetEffect(seam.EffectCommitted) // after the store confirmed the write
//		return nil
//	}
