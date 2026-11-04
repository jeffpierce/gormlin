package jobcontrol


// warnOnTransition logs a condition the orphan reconciliation loop re-observes
// every pass: WARN the first time the cause appears under key, DEBUG while the
// same cause repeats. clearRepeat ends the episode so the next failure warns
// again.
func (a *Authority) warnOnTransition(key, cause, message string, attrs ...any) {
	if prior, ok := a.repeats.Swap(key, cause); ok && prior == cause {
		a.Logger.Debug(message+" (repeat)", attrs...)
		return
	}
	a.Logger.Warn(message, attrs...)
}

func (a *Authority) clearRepeat(key string) { a.repeats.Delete(key) }
