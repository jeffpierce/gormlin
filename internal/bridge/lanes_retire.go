package bridge

// Retire stops lane admission and cancels the shared job context immediately.
// It returns the exact number of admitted jobs still unsettled at this edge;
// Close can later wait for those callbacks to acknowledge cancellation.
func (l *Lanes) Retire() int {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return 0
	}
	l.closed = true
	cancelled := l.pendingJobs
	l.jobCancel()
	l.lifetimeCancel()
	notify(l.command)
	notify(l.cancel)
	notify(l.diagnostic)
	if !l.closeStarted {
		l.closeStarted = true
		go func() {
			l.drainWg.Wait()
			l.recoveryWg.Wait()
			l.waitIngress()
			close(l.closeDone)
		}()
	}
	l.mu.Unlock()
	return cancelled
}
