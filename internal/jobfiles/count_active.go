package jobfiles

// CountActive counts the active jobs of kind in state from the in-process
// index. No job is copied: a count for the window's header is a map walk, so
// it holds the placement lock no longer than that.
func (s *Store) CountActive(kind, state string) (int, error) {
	finish, err := s.beginUse()
	if err != nil {
		return 0, err
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refuseUncertainListLocked(kind); err != nil {
		return 0, err
	}
	if err := s.awaitActiveLocked(); err != nil {
		return 0, err
	}
	if err := s.refuseUncertainListLocked(kind); err != nil {
		return 0, err
	}
	n := 0
	for _, job := range s.active {
		if job.Kind == kind && job.State == state {
			n++
		}
	}
	return n, nil
}
