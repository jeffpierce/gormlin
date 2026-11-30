package dagcontrol

import (
	"context"
	"log/slog"
	"time"
)

const (
	runsPerScan        = 25
	admissionsPerScan  = 2
	runEvidencePerScan = 25
	runEvidenceBudget  = 10 * time.Second
)

// tick is one pass over a page of runs: admissions are recovered, results are
// reconciled and dependents are admitted (two per pass, as pacing). A pass that leaves more pages, or that
// used its admissions, owes itself another pass at once; a sweep that ends after a change arrived during it
// starts again, since its earlier pages were read before the change.
func (s *Service) tick() {
	s.recoverPendingCancel()
	if s.cursor == 0 {
		s.sweepGen = s.book.generation()
		s.mergeWakeSeen = false
	}
	after := s.cursor
	runs, more, err := s.cfg.Store.ScanRuns(s.ctx, after, runsPerScan)
	if err != nil {
		c := cause(err)
		s.scanFailing.Fail(s.cfg.Logger, slog.LevelWarn, "scan", c, "DAG discovery unavailable", "cause", c, "effect", "no runs are advanced until the scan recovers; retried at backoff")
		s.book.armScanRetry()
		return
	}
	s.book.disarmScanRetry()
	s.scanFailing.Recover(s.cfg.Logger, "scan", "DAG discovery recovered")
	remaining, paced := admissionsPerScan, false
	for _, run := range runs {
		if s.ctx.Err() != nil {
			return
		}
		if run.State == "running" {
			s.startQueuedRetries(run.RunID)
		}
		if s.settledRun(run) {
			continue
		}
		// Stop delivery is not part of this pass: it runs on its own goroutines (cancel_deliver.go),
		// so a slow run ahead of this one never delays it.
		started := time.Now()
		ctx, cancel := context.WithTimeout(s.ctx, runPassBudget)
		stage := "admission_recovery"
		err = s.cfg.Store.RecoverAdmissions(ctx, run.RunID)
		if err == nil {
			stage = "source_reconcile"
			err = s.cfg.Store.Reconcile(ctx, run.RunID)
		}
		state := s.holds[run.RunID]
		if err == nil && !time.Now().Before(state.until) {
			// Work held for its goal starts at once, outside the admission pacing below.
			stage = "goal_release"
			_, err = s.cfg.Store.ReleaseGoalHeld(ctx, run.RunID)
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
				n, left, err = s.cfg.Store.RetryTransientWaits(ctx, run.RunID, remaining)
				remaining -= n
				paced = paced || left
				if err == nil && remaining > 0 {
					stage = "dependency_admission"
					n, err = s.cfg.Store.Advance(ctx, run.RunID, remaining)
					remaining -= n
				}
				paced = paced || remaining == 0
			}
		}
		cancel()
		if run.State == "held" || run.State == "running" || run.State == "pending" {
			wakeCtx, finishWake := context.WithTimeout(s.ctx, runPassBudget)
			s.deliverMergeConflictWakes(wakeCtx, run.RunID)
			finishWake()
		}
		if err != nil {
			s.hold(run.RunID, string(run.State), stage, err, time.Since(started))
		} else if s.noteSettled(run); !time.Now().Before(state.until) {
			delete(s.holds, run.RunID)
		}
	}
	s.goalHeld.Store(s.cfg.Store.HasGoalHeldWork())
	switch {
	case paced:
		s.signal("admission_pacing", false) // the same page again, with fresh admissions
	case more && len(runs) > 0:
		s.cursor = runs[len(runs)-1].Sequence
		s.signal("next_page", false)
	default:
		s.cursor = 0
		s.mergeWakeOwed.Store(s.mergeWakeSeen)
		if s.book.generation() != s.sweepGen {
			s.signal("changed_during_sweep", false)
		}
	}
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
