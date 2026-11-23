package jobfiles

import "context"

// ForgetUncertainWrite has nothing to forget: a failed write leaves no marker
// (see failEnvelopeWriteLocked), so it reports that none existed and succeeds.
// It stays only so its caller still compiles; the caller drops it.
func (s *Store) ForgetUncertainWrite(ctx context.Context, id string) (had bool, err error) {
	return false, nil
}
