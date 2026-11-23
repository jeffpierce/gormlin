package jobfiles

// writeInstalledEnvelopeOutsideRootLocked requires the in-flight entry to be
// installed and marked in-flight under root.mu before physical I/O. Every
// exit, including panic, reacquires root.mu before caller cleanup, and a
// failed or panicked write ends its entry there (failEnvelopeWriteLocked) so
// no failed write leaves anything behind.
func (s *Store) writeInstalledEnvelopeOutsideRootLocked(entry *uncertainEnvelope) (err error) {
	finished := false
	func() {
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			entry.inFlight = false
			if finished && err == nil {
				return
			}
			cause := err
			if !finished {
				cause = errWritePanicked
			}
			s.failEnvelopeWriteLocked(entry, cause)
		}()
		err = s.physicalWrite(entry)
		finished = true
	}()
	return err
}
