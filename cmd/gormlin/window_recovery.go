package main

import (
	"log/slog"
	"time"
)

func (w *windowStartup) startRecoveryObservers() {
	w.workers.Add(2)
	go func() {
		defer w.workers.Done()
		_, err := w.jobs.ReconcileOrphans(w.ctx)
		if err != nil && w.ctx.Err() == nil {
			w.log.Warn("job orphan observation failed", "module", "jobs", "cause_type", "orphan_observation_failed",
				"cause", err.Error(), "effect", "orphaned_jobs_not_reconciled_this_session")
		}
	}()
	go func() {
		defer w.workers.Done()
		// Turns the last stop cut off are settled once, without re-dispatching
		// them; a failed settlement is retried each second while normal
		// controls stay live. Once settled, goal continuations this process
		// recorded but could not bind are recovered one time, when the normal
		// host is published (the first moment the current selection can be read).
		for failures := 0; w.ctx.Err() == nil; {
			err := w.store.SettleInterruptedDispatches(w.ctx)
			if err == nil {
				if failures > 0 {
					w.log.Info("interrupted chat settlement recovered", "module", "conversation", "failed_attempts", failures)
				}
				break
			}
			if w.ctx.Err() == nil {
				// Warn on the transition to failing; the once-a-second retries are DEBUG.
				level := slog.LevelDebug
				if failures == 0 {
					level = slog.LevelWarn
				}
				failures++
				w.log.Log(w.ctx, level, "interrupted chat settlement retry", "module", "conversation", "cause_type", "interrupted_settlement_failed",
					"cause", err.Error(), "effect", "turns_cut_off_by_last_stop_stay_unsettled", "failed_attempts", failures)
			}
			if !waitStartupRetry(w.ctx, time.Second) {
				return
			}
		}
		select {
		case <-w.ctx.Done():
		case <-w.publishedCh:
			w.recoverGoalContinuations()
		}
		// Initial recovery, then a recheck only when what it reads may have
		// changed (goal_child_wake_watch.go); idle work does not poll.
		w.watchGoalChildWakes()
	}()
}
