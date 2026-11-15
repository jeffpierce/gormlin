package ownership

// Close stops new admission, joins the watcher and transition callers, then
// settles the newest pending latch write before returning.
func (a *Authority) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closing = true
		a.mu.Unlock()
		a.lifeCancel()
		<-a.watchDone
		a.operations.Wait()
		close(a.latchStop)
	})
	<-a.latchDone
	a.closeRetryMu.Lock()
	defer a.closeRetryMu.Unlock()
	// The stopped writer still owns an unsuccessful latest revision. A later
	// explicit close/retry joins that same final intent, never a new authority.
	if a.closeObserved && a.closeErr != nil {
		a.closeErr = a.flushLatestForClose()
	}
	a.closeObserved = true
	return a.closeErr
}

func (a *Authority) beginOperation() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return false
	}
	a.operations.Add(1)
	return true
}
