package jobfiles

// The caller has installed an in-flight marker and placement owner for this ID.
// Mediated same-ID creation, placement and sidecar mutation therefore wait or
// fail while this inspection runs without the shared root mutex.
func (s *Store) inspectPinnedAbsent(id string) (bool, error) {
	home, err := s.uniqueLocked(id, ".json", "")
	if err != nil {
		return false, err
	}
	if home != "" {
		return true, nil
	}
	if err = s.rejectOrphanSidecarsLocked(id); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) inspectPinnedAbsentOutsideRootLocked(id string, inspect func(string) (bool, error)) (bool, error) {
	s.mu.Unlock()
	defer s.mu.Lock()
	return inspect(id)
}
