package jobfiles

// Done returns one stable receive-only channel that closes after this exact
// reservation and every bound resource have actually been released. Transfer
// and worker acknowledgement alone are not completion. A nil receiver gives a
// nil channel. Jobs locks are released before signalling; consumers must also
// schedule any callback outside their own owner/lifecycle locks.
func (r *FinalizationRelease) Done() <-chan struct{} {
	if r == nil {
		return nil
	}
	return r.done
}
func (r *FinalizationRelease) signalCompletion() {
	if r == nil || r.done == nil {
		return
	}
	r.doneOnce.Do(func() { close(r.done) })
}
