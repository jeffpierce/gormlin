package jobfiles

// TryDrainFinalizationReleases retries only transferred slots, without a
// background goroutine. ErrStoreBusy means at least one slot remains owned.
func (s *Store) TryDrainFinalizationReleases() error {
	if s == nil || !s.lifeMu.TryLock() {
		return ErrStoreBusy
	}
	slots := make([]*FinalizationRelease, 0, len(s.releaseSlots))
	for slot := range s.releaseSlots {
		slots = append(slots, slot)
	}
	s.lifeMu.Unlock()
	busy := false
	for _, slot := range slots {
		if !slot.tryDrainOne() {
			busy = true
		}
	}
	if busy {
		return ErrStoreBusy
	}
	return nil
}

// tryDrainOne releases its reservation mutex before publishing completion,
// including on a panic after an actual retirement.
func (r *FinalizationRelease) tryDrainOne() bool {
	if !r.mu.TryLock() {
		return false
	}
	defer func() {
		completed := r.closed.Load()
		r.mu.Unlock()
		if completed {
			r.signalCompletion()
		}
	}()
	if r.closed.Load() {
		return true
	}
	return r.transferred.Load() && r.tryReleaseLocked() == nil
}
