package dag

// insert adds a new run, assigning the next sequence.
func (s *Store) insert(r *runDoc) (result error) {
	var notices []func()
	var attemptedHere bool
	s.mu.Lock()
	defer func() {
		original := recover()
		s.mu.Unlock()
		if original == nil && result != nil {
			result = &runWriteDispositionError{RunID: r.RunID, AttemptedHere: attemptedHere, Cause: result}
		}
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		flushRunNotices(&notices)
	}()
	if err := s.loadLocked(&notices); err != nil {
		return err
	}
	if err := s.unknownCatalogLocked(); err != nil {
		return err
	}
	for _, o := range s.reg.runs {
		if o.Sequence >= r.Sequence {
			r.Sequence = o.Sequence + 1
		}
	}
	if r.Sequence == 0 {
		r.Sequence = 1
	}
	if r.CreateReplay != nil {
		// The original receipt is part of this run's atomic envelope. The
		// revision describes this insertion, not a later unrelated update.
		r.CreateReplay.Result.Revision = s.reg.catalog + 1
	}
	attempted, err := s.persistDeferredAttempt(r, &notices)
	attemptedHere = attempted
	if err != nil {
		return err
	}
	s.reg.runs[r.RunID] = r
	s.reg.catalog++
	return nil
}
