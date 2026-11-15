package main

import "context"

// Goal intent recovery shares the interrupted-dispatch coordinator. Only the
// published normal owner graph can resolve the operator's current selection.
func (w *windowStartup) recoverGoalContinuations() {
	w.mu.RLock()
	normal, published := w.normal, w.published
	w.mu.RUnlock()
	if !published || normal == nil || normal.recoverGoals == nil || w.ctx.Err() != nil {
		return
	}
	if err := normal.recoverGoals(w.ctx); err != nil && w.ctx.Err() == nil {
		w.log.Warn("goal continuation recovery failed", "module", "goals", "cause_type", "continuation_recovery_failed", "cause", err.Error(), "effect", "goal_continuations_not_resumed")
	}
}

// retryGoalChildWakes rechecks only durable child-job wake dispositions;
// unknown or already-claimed effects remain held by the owning runtime.
func (w *windowStartup) retryGoalChildWakes(ctx context.Context) error {
	w.mu.RLock()
	normal, published := w.normal, w.published
	w.mu.RUnlock()
	if !published || normal == nil || normal.retryChildWakes == nil {
		return nil
	}
	return normal.retryChildWakes(ctx)
}

func (w *windowStartup) childWakeRetrySignal() <-chan struct{} {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.normal == nil || !w.published {
		return nil
	}
	return w.normal.childWakeRetry
}
