package jobfiles

// Helpers for the active set's full-index side: comparing it with the index and
// starting the index build in the background.

func diffEnvelopes(have, want map[string]Job) (missing, extra, changed int) {
	for id, w := range want {
		h, ok := have[id]
		switch {
		case !ok:
			missing++
		case !sameEnvelope(h, w):
			changed++
		}
	}
	for id := range have {
		if _, ok := want[id]; !ok {
			extra++
		}
	}
	return missing, extra, changed
}

func sameEnvelope(a, b Job) bool {
	return a.ID == b.ID && a.Kind == b.Kind && a.Title == b.Title && a.State == b.State && a.Cause == b.Cause &&
		a.Owner == b.Owner && a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt)
}

// BuildIndexInBackground starts the full index build now, for composition to
// call after the first window is published. It returns at once; the channel
// delivers the build's error (nil on success) and is buffered. A build that is
// already running or done is joined, not repeated. trigger names the caller in
// the 'jobs index built' line. The build is the store's own background work:
// Close waits for it (beginIndexWork) instead of reporting a caller's
// operation, because a build that adopts the index also writes the active set.
func (s *Store) BuildIndexInBackground(trigger string) <-chan error {
	done := make(chan error, 1)
	if !s.beginIndexWork() {
		done <- ErrStoreClosed
		return done
	}
	go func() {
		defer s.indexWork.Done()
		s.mu.Lock()
		if !s.allIndexed && trigger != "" {
			s.indexTrigger = trigger
		}
		err := s.awaitActiveLocked()
		s.mu.Unlock()
		done <- err
	}()
	return done
}
