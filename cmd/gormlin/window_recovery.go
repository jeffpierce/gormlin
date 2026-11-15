package main

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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
		// Initial recovery plus explicitly signalled child-owner failures; idle
		// work does not poll. Uncertain claims stay held rather than replayed.
		lastCause := ""
		pending := true
		for w.ctx.Err() == nil {
			if !pending {
				select {
				case <-w.ctx.Done():
					return
				case <-w.childWakeRetrySignal():
				}
			}
			err := w.retryGoalChildWakes(w.ctx)
			if err == nil {
				if lastCause != "" {
					w.log.Info("goal child wake retry recovered", "module", "goals")
				}
				lastCause = ""
				pending = false
				continue
			}
			if w.ctx.Err() != nil {
				return
			}
			cause, _ := diag.RedactOperatorSummary(err.Error())
			if chars := []rune(cause); len(chars) > 512 {
				cause = string(chars[:512])
			}
			if cause == "" {
				cause = "The child-wake owner returned an error."
			}
			if cause != lastCause {
				lastCause = cause
				w.log.Warn("goal child wake remains held", "module", "goals", "cause", lastCause, "effect", "retained child wake will be checked again without replaying uncertain delivery")
			}
			pending = waitStartupRetry(w.ctx, 30*time.Second)
		}
	}()
}
