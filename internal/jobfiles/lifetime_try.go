package jobfiles

import "context"

// TryAuthorityID observes this wrapper's open root generation without waiting
// or retaining it. Close can follow immediately; callers requiring a stable
// authority must hold their own root lease and validate later operations.
func (s *Store) TryAuthorityID(ctx context.Context) (string, error) {
	if s == nil || ctx == nil {
		return "", ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	done := ctx.Done()
	if !s.lifeMu.TryLock() {
		return "", ErrFinalizationBusy
	}
	if s.closed || s.rootAuthority == nil {
		s.lifeMu.Unlock()
		return "", ErrStoreClosed
	}
	select {
	case <-done:
		s.lifeMu.Unlock()
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", context.Canceled
	default:
	}
	id := s.rootAuthority.generation
	s.lifeMu.Unlock()
	return id, nil
}
