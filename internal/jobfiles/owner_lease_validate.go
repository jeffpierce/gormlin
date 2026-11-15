package jobfiles

import "context"

// TryValidate verifies this exact live wrapper and job lease without waiting.
// It is an observation: the caller must retain this same lease and prevent
// concurrent release for every effect that relies on it.
func (p *OwnerOperationLease) TryValidate(ctx context.Context, s *Store, id string) error {
	if p == nil || s == nil || ctx == nil {
		return ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := ctx.Done()
	if !p.mu.TryLock() {
		return ErrFinalizationBusy
	}
	if p.closed || p.store != s || p.id != id {
		p.mu.Unlock()
		return ErrFinalizationChanged
	}
	if !s.lifeMu.TryLock() {
		p.mu.Unlock()
		return ErrFinalizationBusy
	}
	if s.closed || s.rootAuthority == nil {
		s.lifeMu.Unlock()
		p.mu.Unlock()
		return ErrStoreClosed
	}
	select {
	case <-done:
		s.lifeMu.Unlock()
		p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.Canceled
	default:
	}
	s.lifeMu.Unlock()
	p.mu.Unlock()
	return nil
}
