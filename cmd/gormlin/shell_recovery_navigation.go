package main

// Replacement and activation take the same admission lock. Once navigation is
// dispatched it may take effect; a newer attempt cannot be published until it
// returns. Late retries and terminal callbacks cannot claim that newer owner.
func (r *shellRecovery) navigateCurrent(attempt *shellRecoveryAttempt, target string) (error, bool) {
	r.effectMu.Lock()
	defer r.effectMu.Unlock()
	r.mu.Lock()
	current := r.pending == attempt && attempt.epoch == r.epoch && !r.paused && !r.closed && !r.exhausted
	r.mu.Unlock()
	if !current || r.closing() {
		return nil, false
	}
	return r.navigate(target), true
}

func (a *shellRecoveryAttempt) cancel() {
	a.cancelOnce.Do(func() {
		if a.cancelled != nil {
			close(a.cancelled)
		}
	})
}
