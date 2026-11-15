package jobfiles

// writeInstalledEnvelopeOutsideRootLocked requires the exact marker to be
// installed and marked in-flight under root.mu before physical I/O. Every
// exit, including panic, reacquires root.mu before caller cleanup.
func (s *Store) writeInstalledEnvelopeOutsideRootLocked(entry *uncertainEnvelope) (err error) {
	blockedBeforeRename := false
	func() {
		s.mu.Unlock()
		defer func() { s.mu.Lock(); entry.inFlight = false }()
		name := entry.home + "/" + entry.job.ID + ".json"
		if s.writeJSON != nil {
			err = s.writeJSON(name, entry.job)
		} else {
			blockedBeforeRename, err = s.files.WriteJSONWithReplacementProbe(name, entry.job)
		}
	}()
	if err != nil && blockedBeforeRename {
		s.completeEnvelopeWriteLocked(entry.job.ID)
	}
	return err
}
