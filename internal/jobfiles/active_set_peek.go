package jobfiles

import "time"

// peekActiveSetLocked turns the saved active set on from its file when the file can be trusted, and never builds
// the full index. ok reports whether the set is on afterwards; when it is not, why says so in words for the log.
// A file that cannot be trusted changes nothing here: the next ensureActiveSetLocked reads it again and logs the
// cause when it builds the index. The caller holds mu; after, if non-nil, logs and runs once mu is released.
func (s *Store) peekActiveSetLocked() (after func(), ok bool, why string) {
	a := &s.aset
	switch {
	case a.on:
		return nil, true, ""
	case a.enabled:
		return nil, false, "the saved active set is off: " + a.cause
	case a.touched:
		return nil, false, "jobs changed before the active set was opened"
	}
	started := time.Now()
	jobs, size, cause := s.loadActiveSetFile()
	if cause != "" {
		// Nothing is switched on: the full build that follows (ensureActiveSetLocked) reads the file again,
		// reaches the same verdict and logs it, exactly as if this look had not happened.
		return nil, false, cause
	}
	a.enabled = true
	a.inUse.Store(true)
	a.jobs, a.on, a.seq, a.saved, a.marker = jobs, true, 0, 0, false
	n := len(jobs)
	return func() {
		s.log.Info("jobs active set loaded", "module", "jobs", "jobs", n, "bytes", size,
			"elapsed_ms", time.Since(started).Milliseconds(), "source", "file", "cause", "file current")
	}, true, ""
}
