package main

import (
	"time"
)

func (w *windowStartup) startRecoveryObservers() {
	w.workers.Add(2)
	go func() {
		defer w.workers.Done()
		_, err := w.jobs.ReconcileOrphans(w.ctx)
		if err != nil && w.ctx.Err() == nil {
			w.log.Warn("job orphan observation failed", "module", "jobs", "cause_type", "orphan_observation_failed")
		}
	}()
	go func() {
		defer w.workers.Done()
		// Old endpoint/process owners are checked without re-dispatching a turn.
		// Unknown observations keep being retried while normal controls remain live.
		for w.ctx.Err() == nil {
			if err := w.store.SettleInterruptedDispatches(w.ctx); err != nil && w.ctx.Err() == nil {
				w.log.Warn("interrupted chat settlement retry", "module", "conversation", "cause_type", "interrupted_settlement_failed")
			} else if err == nil {
				w.recoverGoalContinuations()
			}
			if !waitStartupRetry(w.ctx, time.Second) {
				return
			}
		}
	}()
}
