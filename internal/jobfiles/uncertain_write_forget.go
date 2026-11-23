package jobfiles

import (
	"context"
	"errors"
)

// ForgetUncertainWrite clears the root-owned marker a failed write left on
// id, for an owner that settles the outcome itself by reading the file back
// and adopting what is on disk. It reports whether a marker existed. The
// marker only exists to stop a later writer overwriting an attempt that may
// have landed; once the owner has read the file, that doubt is gone.
// A write still in flight (ErrFinalizationBusy) or a closed store is returned
// and the marker stays.
func (s *Store) ForgetUncertainWrite(ctx context.Context, id string) (had bool, err error) {
	claim, _, _, err := s.ClaimUncertainWrite(id)
	if err != nil {
		if errors.Is(err, ErrNoUncertainWrite) {
			return false, nil
		}
		return false, err
	}
	defer claim.Close()
	claim.mu.Lock()
	claim.verified = true
	claim.mu.Unlock()
	guard, err := claim.TryCommit(ctx)
	if err != nil {
		return true, err
	}
	defer guard.Release()
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		return true, err
	}
	if cleanup != nil {
		cleanup()
	}
	return true, nil
}
