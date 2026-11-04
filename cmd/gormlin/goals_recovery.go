package main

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
