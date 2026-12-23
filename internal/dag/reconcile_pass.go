package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observed is what the conversation side currently says about one attempt. It
// is gathered from a private copy of the run so no conversation call runs
// under the registry mutex.
type observed struct {
	task, attempt seam.OpaqueID
	observations  []seam.ChildResultObservation
	latest        seam.ChildResultObservation
	operation     string
	invoked       bool
	// open is the newest result when it left the task open; live says a newer
	// turn already runs, and wait why the next one may not start yet.
	open   *seam.ChildResultObservation
	origin seam.OpaqueID
	live   bool
	wait   string
}

// Reconcile brings a run's attempts, holds, task readiness and state in line
// with the qualified child results the conversation side has produced. The
// pass is one unit (dag.reconcile); each change it saves is a child unit
// (dag.attempt.transition) written after the run write, and each worktree it
// offers is another (dag.worktree.offer).
func (s *Store) Reconcile(ctx context.Context, runID seam.OpaqueID) (err error) {
	ctx, unit := startDAGUnit(ctx, s.log, unitReconcile)
	unit.Set("run_id", string(runID))
	var rec recoveryWrites
	saved := false
	var offers offerCounts
	committed := func() bool { return passCommitted(rec.committed(), saved, offers) }
	defer unit.End(&err)
	defer func() {
		settlePass(unit, seam.PhaseReconciliation, committed(), err)
		if err != nil && rec.uncertain {
			unit.SetEffect(seam.EffectUnknown)
		}
	}()
	stop := unit.Stage("recover_admissions")
	rec, err = s.recoverAdmissionsCounted(ctx, runID)
	stop()
	rec.count(unit)
	if ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	// observeRun skips pending admissions. Even if one assignment could not be
	// restored, save known terminal siblings and return the recovery error.
	recoveryErr := err
	stop = unit.Stage("observe")
	run, seen, observeErr := s.observeRun(ctx, runID)
	stop()
	unit.Count("attempts_observed", int64(len(seen)))
	if err = errors.Join(recoveryErr, observeErr); err != nil {
		// A task starting or an unreadable assignment cannot prevent a
		// sibling's terminal result from being saved. No start, worktree
		// offer or retry is issued on an incomplete pass.
		terminal := seen[:0]
		for _, o := range seen {
			if o.latest.ResultID != "" && terminalAttempt(string(o.latest.Outcome)) {
				terminal = append(terminal, o)
			}
		}
		if len(terminal) == 0 || ctx.Err() != nil {
			return err
		}
		seen = terminal
	}
	stop = unit.Stage("commit")
	var writeErr error
	saved, writeErr = s.commitReconciledSaved(ctx, runID, seen)
	stop()
	if writeErr != nil || err != nil {
		return errors.Join(writeErr, err)
	}
	s.armUnstartedAttempts(run, seen)
	s.armTransientRetries(runID)
	if err = s.continueOpenTasks(ctx, runID, seen); err != nil {
		return err
	}
	stop = unit.Stage("offer_worktrees")
	offers, err = s.offerFinishedWorktreesCounted(ctx, runID)
	stop()
	unit.Count("worktrees_offered", int64(offers.saved))
	unit.Count("worktree_offers_failed", int64(offers.failed))
	unit.Count("worktree_offers_refused", int64(offers.refused))
	unit.Count("offers_kept_by_review", int64(offers.kept))
	if err == nil {
		endCleanPass(unit, committed(), offers)
	}
	return err
}

// endCleanPass ends a Reconcile pass that returned nil. A saved record of a
// failed offer is a save, but the pass did not get that worktree reviewed: it
// ends partial with the first such failure's cause, never completed.
func endCleanPass(u *diag.Unit, committed bool, offers offerCounts) {
	switch {
	case offers.failed > 0:
		u.SetOutcome(seam.UnitOutcomePartial)
		u.SetEffect(seam.EffectCommitted)
		u.SetCause(offers.failure)
		u.SetCauseFrom(offers.failureUnit.FailureRef()) // a zero ref keeps the cause above
	case committed:
		u.SetEffect(seam.EffectCommitted)
	default:
		u.SetOutcome(seam.UnitOutcomeNoop)
		u.SetEffect(seam.EffectNone)
	}
}

// passCommitted reports whether a Reconcile pass saved anything. A proposal or
// discard the review authority kept is a committed effect of the pass even
// when the DAG save after it failed or was busy, and so is a saved record of a
// failed offer.
func passCommitted(recovered, saved bool, offers offerCounts) bool {
	return recovered || saved || offers.saved > 0 || offers.failed > 0 || offers.kept > 0 || offers.refused > 0
}

// observeRun gathers what the conversation side says about each admitted
// attempt, outside the registry mutex.
func (s *Store) observeRun(ctx context.Context, runID seam.OpaqueID) (*runDoc, []observed, error) {
	producer, identity, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return nil, nil, err
	}
	run, err := s.copyRun(runID)
	if err != nil {
		return nil, nil, err
	}
	var seen []observed
	var failed error
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.WorkOriginID == "" || a.AdmissionPending != nil {
				continue
			}
			if err := ctx.Err(); err != nil {
				return run, seen, err
			}
			o, err := s.observeAttempt(ctx, producer, identity, run, t.ID, a)
			if err != nil {
				failed = errors.Join(failed, fmt.Errorf("observe attempt %s: %w", a.ID, err))
				continue
			}
			seen = append(seen, o)
		}
	}
	return run, seen, failed
}

func (s *Store) observeAttempt(ctx context.Context, producer *conversation.WorkProducer, identity seam.WorkProducerIdentity, run *runDoc, task seam.OpaqueID, a *attemptDoc) (observed, error) {
	o := observed{task: task, attempt: a.ID, origin: a.WorkOriginID}
	var err error
	o.observations, err = s.attemptObservations(ctx, producer, run, task, a.ID)
	if err != nil {
		return o, err
	}
	o.latest, err = s.effectiveObservation(ctx, o.observations)
	if err != nil {
		return o, err
	}
	o.operation, err = s.invocationOperation(ctx, identity, a.WorkOriginID)
	if err != nil {
		return o, err
	}
	if o.operation == "" && o.latest.ResultID != "" {
		o.operation = string(o.latest.Source.OperationID)
	}
	if o.latest.ResultID == "" && run.task(task).Current == a.ID {
		if o.invoked, err = s.joinOriginHasInvocation(ctx, a.WorkOriginID); err != nil {
			return o, err
		}
		if o.open = openTurn(o.observations); o.open != nil {
			if o.live, err = s.invocationActive(ctx, a.WorkOriginID); err != nil || o.live {
				return o, err
			}
			var next seam.NextTaskTurn
			next, err = s.NextTaskTurn(ctx, a.WorkOriginID)
			o.wait = next.Wait
		}
	}
	return o, err
}
