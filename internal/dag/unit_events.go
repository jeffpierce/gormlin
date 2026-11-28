package dag

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DAG unit kinds. Each names one unit of work that ends in exactly one
// canonical event (diag.UnitEventMessage), written by its owner after the
// work's effect is persisted or known not to be.
const (
	unitReconcile        = "dag.reconcile"          // one Reconcile pass over one run
	unitAdmissionRecover = "dag.admission.recover"  // one RecoverAdmissions call run on its own
	unitTransition       = "dag.attempt.transition" // one attempt or task change Reconcile saved
	unitWorktreeOffer    = "dag.worktree.offer"     // one finished attempt's worktree offered for review
	unitReviewAdvance    = "dag.review.advance"     // one pass admitting what review rejections ordered
	unitReviewStep       = "dag.review.step"        // one ordered escalation or reviewer rerun admitted
	unitReviewHoldSave   = "dag.review.hold"        // one hold of a task whose escalation can never be admitted
)

func startDAGUnit(ctx context.Context, log *slog.Logger, kind string) (context.Context, *diag.Unit) {
	return diag.StartUnit(ctx, log, diag.UnitSpec{Kind: kind, Module: seam.ModuleDAG})
}

// settleUnitOnError states how a unit ended when it returns an error, with the
// typed cause in phase. Defer it right after the unit's own End so it runs
// first:
//
//	defer unit.End(&err)
//	defer settleUnitOnError(unit, seam.PhaseReconciliation, &err)
//
// A clean return records nothing here: the unit sets its effect itself, at the
// point the effect is confirmed.
func settleUnitOnError(u *diag.Unit, phase seam.Phase, errp *error) {
	if u == nil || errp == nil || *errp == nil {
		return
	}
	outcome, effect := unitEnd(*errp)
	if outcome != seam.UnitOutcomeUnset {
		u.SetOutcome(outcome)
	}
	u.SetEffect(effect)
	u.SetCause(diagnosticUnitCause(phase, *errp))
}

// transition is one attempt or task change prepared inside a run mutation. It
// is only a record until the mutation returns: Reconcile writes it as an
// event once the run file holds it, and drops it when the write failed (the
// pass's own event then says so and counts it).
type transition struct {
	name          string // attempt_reconciled, worker_hold, reviewer_hold, review_escalation, review_hold
	held          bool
	actionable    bool // an operator must act and nothing else tells them: WARN at every floor
	task, attempt seam.OpaqueID
	operation     string // the attempt's invocation operation, when known
	cause         seam.Cause
	fields        []slog.Attr
}

// transitions collects one mutation's changes. A nil collector ignores add,
// for callers (tests, the single-hold path) that write their own event.
type transitions struct{ rows []transition }

func (c *transitions) add(t transition) {
	if c != nil {
		c.rows = append(c.rows, t)
	}
}

// savedAt stamps the run revision that holds these changes on every row that
// cites one: rows are prepared before the mutation's touch, so the revision
// they saw is the one before the save.
func (c *transitions) savedAt(revision int64) {
	if c == nil {
		return
	}
	for i := range c.rows {
		for j, f := range c.rows[i].fields {
			if f.Key == "run_revision" {
				c.rows[i].fields[j] = slog.Int64("run_revision", revision)
			}
		}
	}
}

// reset forgets what an earlier run of the same mutation function prepared.
func (c *transitions) reset() {
	if c != nil {
		c.rows = c.rows[:0]
	}
}

// writeTransitions writes one event per saved change, each a child of the
// unit ctx carries. Call it only after the run write returned nil.
func writeTransitions(ctx context.Context, log *slog.Logger, runID seam.OpaqueID, rows []transition) {
	for _, row := range rows {
		writeTransition(ctx, log, runID, row)
	}
}

func writeTransition(ctx context.Context, log *slog.Logger, runID seam.OpaqueID, row transition) {
	_, unit := diag.StartUnit(ctx, log, diag.UnitSpec{Kind: unitTransition, Module: seam.ModuleDAG, OperationID: seam.OpaqueID(row.operation)})
	defer unit.End(nil)
	unit.Set("run_id", string(runID))
	unit.Set("task_id", string(row.task))
	unit.Set("attempt_id", string(row.attempt))
	unit.Set("transition", row.name)
	for _, f := range row.fields {
		unit.Set(f.Key, f.Value.Any())
	}
	if row.held {
		unit.SetOutcome(seam.UnitOutcomeHeld)
	}
	if row.actionable {
		unit.MarkOperatorActionable()
	}
	if !row.cause.IsZero() {
		unit.SetCause(row.cause)
	}
	unit.SetEffect(seam.EffectCommitted)
}

// holdCause is the cause a DAG hold carries: a closed reason the DAG chose,
// not an error.
func holdCause(reason string) seam.Cause {
	return seam.Cause{Source: "internal/dag", Type: reason, Phase: seam.PhaseReconciliation}
}

// endAfterRelease ends a unit that runs inside an admission or offering
// batch. Defer it directly in place of unit.End. The unit logs through the
// real logger, not admissionLogger: that wrapper re-checks the floor when it
// flushes, which drops a must-record event (operator-actionable or unknown
// effect at WARN) behind an ERROR floor. Ending is queued instead, so the
// event still leaves only after the owner releases, and diag decides its
// floor. elapsed_ms then includes the wait for the release; stage_ms do not.
func endAfterRelease(ctx context.Context, u *diag.Unit, errp *error) {
	p := recover()
	var err error
	if errp != nil {
		err = *errp
	}
	queueAdmissionNotice(ctx, func() { endUnit(u, err, p) })
	if p != nil {
		panic(p)
	}
}

// endUnit ends u with err, recording p as a panic when there was one. End
// re-raises it; the work's own panic already went on in endAfterRelease.
func endUnit(u *diag.Unit, err error, p any) {
	if p == nil {
		u.End(&err)
		return
	}
	defer func() { _ = recover() }()
	defer u.End(&err)
	panic(p)
}

// settlePass states how a pass unit ended when err is not nil. committed says
// the pass saved something before err (earlier steps, a recovery, a fallback
// hold): its effect is committed unless err is an unconfirmed write, which
// stays unknown/unknown so a retry decision sees the uncertainty (the pass's
// counts still say what it saved). A later yield (another owner holds the
// run) is still superseded; any other error after a commit makes the pass
// partial. Without a
// commit, err is classified as unitEnd does. The outcome is always set, so a
// pass that records a swallowed save error and returns nil still ends failed
// rather than completed.
func settlePass(u *diag.Unit, phase seam.Phase, committed bool, err error) {
	if u == nil || err == nil {
		return
	}
	outcome, effect := unitEnd(err)
	if outcome == seam.UnitOutcomeUnset {
		switch {
		case errors.Is(err, context.Canceled):
			outcome = seam.UnitOutcomeCancelled
		case errors.Is(err, context.DeadlineExceeded):
			outcome = seam.UnitOutcomeTimeout
		default:
			outcome = seam.UnitOutcomeFailed
		}
	}
	if committed && effect != seam.EffectUnknown {
		effect = seam.EffectCommitted
		switch outcome {
		case seam.UnitOutcomeSuperseded, seam.UnitOutcomeUnknown, seam.UnitOutcomeCancelled, seam.UnitOutcomeTimeout:
		default:
			outcome = seam.UnitOutcomePartial
		}
	}
	u.SetOutcome(outcome)
	u.SetEffect(effect)
	u.SetCause(diagnosticUnitCause(phase, err))
}
