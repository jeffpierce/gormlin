package dagcontrol

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	runsPerScan        = 25
	admissionsPerScan  = 2
	runEvidencePerScan = 25
)

// tick is one pass over a page of runs: admissions are recovered, results are
// reconciled and dependents are admitted (two per pass, as pacing). A pass that leaves more pages, or that
// used its admissions, owes itself another pass at once; a sweep that ends after a change arrived during it
// starts again, since its earlier pages were read before the change.
//
// The pass ends in one dag.pass unit event: counts of runs passed, held and settled, the time spent in
// each stage summed over the page, and why another pass follows. A run's hold is a count here; the hold's
// first occurrence is still reported once by hold (service.go), so a run retried at backoff does not
// write a problem every pass.
func (s *Service) tick(wokenBy string) {
	pass, unit := diag.StartUnit(s.ctx, s.cfg.Logger, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
	defer unit.End(nil) // the pass returns nothing; its outcome is set below
	s.recoverPendingCancel()
	if s.cursor == 0 {
		s.sweepGen = s.book.generation()
		s.mergeWakeSeen = false
	}
	after := s.cursor
	unit.Set("cursor", after)
	unit.Set("woken_by", wokenBy)
	stopScan := unit.Stage("scan")
	runs, more, scanErr := s.cfg.Store.ScanRuns(pass, after, runsPerScan)
	stopScan()
	if scanErr != nil && s.ctx.Err() != nil {
		// The service closed during the scan: not a discovery failure, and nothing was read or advanced.
		unit.SetOutcome(seam.UnitOutcomeCancelled)
		unit.SetEffect(seam.EffectNone)
		unit.Set("cancelled_at", "scan")
		return
	}
	if scanErr != nil {
		s.scanFailing.Fail(s.cfg.Logger, slog.LevelWarn, "scan", causeKey(scanErr), "DAG discovery unavailable", causeAttr(scanErr), "effect", "no runs are advanced until the scan recovers; retried at backoff")
		s.book.armScanRetry()
		// Held, not failed: the scan is retried at backoff and its episode is reported once above.
		unit.SetOutcome(seam.UnitOutcomeHeld)
		unit.SetEffect(seam.EffectNone)
		unit.SetCause(causeOf(scanErr))
		unit.Set("held_at", "scan")
		return
	}
	s.book.disarmScanRetry()
	s.scanFailing.Recover(s.cfg.Logger, "scan", "DAG discovery recovered")
	unit.Count("runs_scanned", int64(len(runs)))
	remaining, paced, interrupted, cancelled := admissionsPerScan, false, false, false
	defer func() { settlePass(unit, remaining, interrupted, cancelled) }()
	for _, run := range runs {
		if s.ctx.Err() != nil {
			unit.Set("cancelled_at", "before_run")
			cancelled = true
			return
		}
		if run.State == "running" {
			s.startQueuedRetries(run.RunID)
		}
		if s.settledRun(run) {
			unit.Count("runs_settled_skipped", 1)
			continue
		}
		var cut bool
		remaining, paced, cut = s.passRun(pass, run, remaining, paced)
		interrupted = interrupted || cut
	}
	s.goalHeld.Store(s.cfg.Store.HasGoalHeldWork())
	if s.ctx.Err() != nil {
		// The service closed during the last run, the goal-held read or after them: the cursor stays and no
		// pass is scheduled, so the next start passes this page again.
		unit.Set("cancelled_at", "after_runs")
		cancelled = true
		return
	}
	switch {
	case paced:
		unit.Set("next", "admission_pacing")
		s.signal("admission_pacing", false) // the same page again, with fresh admissions
	case more && len(runs) > 0:
		s.cursor = runs[len(runs)-1].Sequence
		unit.Set("next", "next_page")
		s.signal("next_page", false)
	default:
		s.cursor = 0
		s.mergeWakeOwed.Store(s.mergeWakeSeen)
		unit.Set("next", "sweep_end")
		if s.book.generation() != s.sweepGen {
			unit.Set("next", "changed_during_sweep")
			s.signal("changed_during_sweep", false)
		}
	}
}

// settlePass names how a pass that read its page ended. The store's own writes are reported where they
// are made (internal/dag); the pass vouches only that it read the page and, where it admitted or released
// work, that the store confirmed those writes. A pass the service closed under ends cancelled, never
// completed, and a run whose store call was cut short leaves the effect unknown.
func settlePass(unit *diag.Unit, remaining int, interrupted, cancelled bool) {
	unit.Count("admissions_left", int64(remaining))
	switch {
	case interrupted:
		unit.SetEffect(seam.EffectUnknown)
	case remaining < admissionsPerScan:
		unit.SetEffect(seam.EffectCommitted)
	default:
		unit.SetEffect(seam.EffectObserved)
	}
	if interrupted || cancelled {
		unit.SetOutcome(seam.UnitOutcomeCancelled)
	}
}

// passRun is one run's part of a pass. pass carries the pass unit, so work the store starts from it is a
// child of the pass. Stage times accumulate on the pass unit; a failed stage holds the run. It reports
// whether the service closed under the run's store calls: such a run is neither passed nor held.
func (s *Service) passRun(pass context.Context, run seam.DAGRunSummary, remaining int, paced bool) (int, bool, bool) {
	unit := diag.UnitFrom(pass)
	// Stop delivery is not part of this pass: it runs on its own goroutines (cancel_deliver.go),
	// so a slow run ahead of this one never delays it.
	started := time.Now()
	ctx, cancel := context.WithTimeout(pass, runPassBudget)
	timed := func(stage string, f func() error) error {
		stop := unit.Stage(stage)
		defer stop()
		return f()
	}
	stage := "admission_recovery"
	err := timed(stage, func() error { return s.cfg.Store.RecoverAdmissions(ctx, run.RunID) })
	if err == nil {
		stage = "source_reconcile"
		err = timed(stage, func() error { return s.cfg.Store.Reconcile(ctx, run.RunID) })
	}
	state := s.holds[run.RunID]
	if err == nil && !time.Now().Before(state.until) {
		// Work held for its goal starts at once, outside the admission pacing below.
		stage = "goal_release"
		err = timed(stage, func() error { _, e := s.cfg.Store.ReleaseGoalHeld(ctx, run.RunID); return e })
	}
	if err == nil && !time.Now().Before(state.until) {
		if remaining == 0 {
			paced = true // this run may have dependents ready; they are admitted on the next pass
		} else {
			// A task waiting out a transient provider failure whose wait is over is started again here, in the
			// same admission pacing; a refused start is that task's own next wait, never the run's hold.
			var n int
			var left bool
			stage = "transient_retry"
			err = timed(stage, func() (e error) { n, left, e = s.cfg.Store.RetryTransientWaits(ctx, run.RunID, remaining); return e })
			remaining -= n
			unit.Count("transient_retries_started", int64(n))
			paced = paced || left
			if err == nil && remaining > 0 {
				stage = "dependency_admission"
				err = timed(stage, func() (e error) { n, e = s.cfg.Store.Advance(ctx, run.RunID, remaining); return e })
				remaining -= n
				unit.Count("dependencies_admitted", int64(n))
			}
			paced = paced || remaining == 0
		}
	}
	cancel()
	if run.State == "held" || run.State == "running" || run.State == "pending" {
		wakeCtx, finishWake := context.WithTimeout(pass, runPassBudget)
		s.deliverMergeConflictWakes(wakeCtx, run.RunID)
		finishWake()
	}
	if err != nil && !s.hold(run.RunID, string(run.State), stage, err, time.Since(started)) {
		unit.Count("runs_interrupted", 1)
		unit.Count("runs_interrupted."+stage, 1)
		return remaining, paced, true
	}
	unit.Count("runs_passed", 1)
	if err != nil {
		unit.Count("runs_held", 1) // counted only once hold recorded it
		unit.Count("runs_held."+stage, 1)
	} else if s.noteSettled(run); !time.Now().Before(state.until) {
		delete(s.holds, run.RunID)
	}
	return remaining, paced, false
}

// releaseHolds lets every held run be passed now instead of at its backoff time: the configuration it was
// refused under changed, or a conversation it was parked on came back.
func (s *Service) releaseHolds() {
	if n := len(s.holds); n > 0 {
		clear(s.holds)
		s.cfg.Logger.Debug("held DAG runs released for this pass", "held", n)
	}
}

// nextDue is the earliest time a held run's backoff, or an armed retry, is due. A run parked on a missing
// conversation is not counted. Zero when nothing is armed, so an idle service has no timer.
func (s *Service) nextDue() time.Time {
	at := s.book.nextRetry()
	for _, h := range s.holds {
		if h.parked || !h.until.After(s.firedThrough) {
			continue
		}
		if at.IsZero() || h.until.Before(at) {
			at = h.until
		}
	}
	return at
}
