package jobfiles

import "fmt"

// CheckFreshIdentity checks both homes before an owner retains a newly minted
// ID. WriteIfAbsent repeats the check atomically when it creates the envelope.
func (s *Store) CheckFreshIdentity(id string) error {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refuseUncertainLocked(id); err != nil {
		return err
	}
	if _, retired := s.retired[id]; retired {
		return fmt.Errorf("job %s was deleted; its identity cannot be reused", id)
	}
	home, err := s.uniqueLocked(id, ".json")
	if err != nil {
		return err
	}
	if home != "" {
		return fmt.Errorf("job %s already has a retained envelope", id)
	}
	return s.rejectOrphanSidecarsLocked(id)
}

// rejectOrphanSidecarsLocked never removes or moves orphan evidence.
func (s *Store) rejectOrphanSidecarsLocked(id string) error {
	for _, ext := range Sidecars {
		home, err := s.uniqueLocked(id, ext)
		if err != nil {
			return err
		}
		if home != "" {
			return fmt.Errorf("job %s has a retained %s sidecar without an envelope; preserve it for recovery", id, ext)
		}
	}
	return nil
}
