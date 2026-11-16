package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// goalCheckInTick is how often parked goals are looked at; a goal is checked
// in on once its agent has been idle for seam.GoalCheckInInterval.
const goalCheckInTick = time.Minute

// startGoalCheckIns keeps active goals worked on: a goal waiting on work that
// has not reported gets a check-in turn each interval until it is complete,
// paused, stopped, blocked or out of budget. It runs for the window's
// lifetime, from the first tick after the normal host is published.
func (w *windowStartup) startGoalCheckIns() {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		select {
		case <-w.ctx.Done():
			return
		case <-w.publishedCh:
		}
		lastCause := ""
		for waitStartupRetry(w.ctx, goalCheckInTick) {
			err := w.checkInOnGoals(w.ctx)
			if err == nil {
				if lastCause != "" {
					w.log.Info("goal check-in recovered", "module", "goals")
				}
				lastCause = ""
				continue
			}
			if w.ctx.Err() != nil {
				return
			}
			cause, _ := diag.RedactOperatorSummary(err.Error())
			if chars := []rune(cause); len(chars) > 512 {
				cause = string(chars[:512])
			}
			if cause != lastCause {
				lastCause = cause
				w.log.Warn("goal check-in failed", "module", "goals", "cause", cause,
					"effect", "a waiting goal was not checked in on; it is tried again each minute")
			}
		}
	}()
}

func (w *windowStartup) checkInOnGoals(ctx context.Context) error {
	w.mu.RLock()
	normal, published := w.normal, w.published
	w.mu.RUnlock()
	if !published || normal == nil || normal.checkInGoals == nil {
		return nil
	}
	return normal.checkInGoals(ctx)
}
