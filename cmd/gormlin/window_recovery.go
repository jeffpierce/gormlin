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
		// Turns the last stop cut off are settled once, without re-dispatching
		// them; a failed settlement is retried each second while normal
		// controls stay live. Once settled, goal continuations this process
		// recorded but could not bind are recovered one time, when the normal
		// host is published (the first moment the current selection can be read).
		for w.ctx.Err() == nil {
			err := w.store.SettleInterruptedDispatches(w.ctx)
			if err == nil {
				break
			}
			if w.ctx.Err() == nil {
				w.log.Warn("interrupted chat settlement retry", "module", "conversation", "cause_type", "interrupted_settlement_failed")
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
	}()
}
